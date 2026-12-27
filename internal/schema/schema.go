// Package schema copies the Source's schema into VDB's PostgreSQL: databases,
// tables and everything around them, the planner's statistics and the
// positions of the sequences. No row is copied.
package schema

import (
	"bytes"
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/virtual-db/vdb-postgres/internal/postgres"
	"github.com/virtual-db/vdb-postgres/internal/source"
)

//go:embed mirror.sql
var mirrorSQL string

// Copier copies databases.
type Copier struct {
	Source         *source.Source
	VDB            *postgres.Server
	SequenceGap    int64
	TrustTextOrder bool
}

func ident(s ...string) string { return pgx.Identifier(s).Sanitize() }

func literal(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// createSQL makes a database like the Source's.
func createSQL(d source.Database) string {
	q := "CREATE DATABASE " + ident(d.Name) + " TEMPLATE template0 OWNER " + ident(d.Owner) +
		" ENCODING " + literal(d.Encoding) + " LC_COLLATE " + literal(d.Collate) + " LC_CTYPE " + literal(d.Ctype)
	switch d.Provider {
	case "i":
		q += " LOCALE_PROVIDER icu ICU_LOCALE " + literal(d.Locale)
		if d.ICURules != "" {
			q += " ICU_RULES " + literal(d.ICURules)
		}
	case "b":
		q += " LOCALE_PROVIDER builtin BUILTIN_LOCALE " + literal(d.Locale)
	default:
		q += " LOCALE_PROVIDER libc"
	}
	return q
}

// Database copies one database. The accounts must be there: they own things.
func (c *Copier) Database(ctx context.Context, d source.Database) error {
	log := slog.With("pkg", "schema", "database", d.Name)
	src, err := c.Source.Connect(ctx, d.Name)
	if err != nil {
		return err
	}
	defer src.Close(ctx)
	var taken bool
	if err := src.QueryRow(ctx, "SELECT EXISTS (SELECT FROM pg_namespace WHERE nspname = 'vdb')").Scan(&taken); err != nil {
		return err
	}
	if taken {
		return fmt.Errorf("database %q has a schema named vdb, which VDB needs for itself", d.Name)
	}

	if d.Name == "postgres" {
		if err := c.VDB.Exec(ctx, "template1", "DROP DATABASE postgres"); err != nil {
			return err
		}
	}
	sameLocale := true
	if err := c.VDB.Exec(ctx, "template1", createSQL(d)); err != nil {
		log.Warn("VDB cannot create the database with the Source's locale; using C.UTF-8", "err", err)
		sameLocale = false
		d.Provider, d.Locale, d.Collate, d.Ctype, d.Encoding = "b", "C.UTF-8", "C.UTF-8", "C.UTF-8", "UTF8"
		if err := c.VDB.Exec(ctx, "template1", createSQL(d)); err != nil {
			return err
		}
	}
	if err := c.VDB.Setup(ctx, d.Name); err != nil {
		return fmt.Errorf("setting up %q: %w", d.Name, err)
	}
	if err := c.pipe(ctx, log, d.Name, "--schema-only", "--no-publications", "--no-subscriptions", "--no-tablespaces"); err != nil {
		return err
	}
	if err := c.VDB.Exec(ctx, d.Name, mirrorSQL); err != nil {
		return fmt.Errorf("preparing the tables of %q: %w", d.Name, err)
	}
	if err := c.matviews(ctx, src, d.Name); err != nil {
		return fmt.Errorf("materialized views of %q: %w", d.Name, err)
	}
	// The statistics go in after mirror.sql: VDB holds none of the rows.
	if err := c.pipe(ctx, log, d.Name, "--statistics-only"); err != nil {
		return err
	}
	if err := c.sequences(ctx, src, d.Name); err != nil {
		return fmt.Errorf("sequences of %q: %w", d.Name, err)
	}
	if err := c.settings(ctx, src, d.Name); err != nil {
		return fmt.Errorf("settings of %q: %w", d.Name, err)
	}
	if !c.TrustTextOrder {
		differs, err := c.collationsDiffer(ctx, src, d.Name)
		if err != nil {
			return fmt.Errorf("collations of %q: %w", d.Name, err)
		}
		if differs || !sameLocale {
			log.Warn("the Source orders texts differently from VDB, so indexes on texts are not used for its tables; " +
				"queries stay correct and can be slower (VDB_SOURCE_TEXT_ORDER)")
			if err := c.VDB.Exec(ctx, "template1", "ALTER DATABASE "+ident(d.Name)+" SET vdb.local_text_order = on"); err != nil {
				return err
			}
		}
	}
	return nil
}

// pipe runs pg_dump on the Source and psql on VDB. An object VDB cannot create,
// such as one of an extension the image lacks, is logged and left out.
func (c *Copier) pipe(ctx context.Context, log *slog.Logger, db string, args ...string) error {
	dsn, env := c.Source.ToolArgs(db)
	dump := exec.CommandContext(ctx, filepath.Join(c.VDB.Bin, "pg_dump"), append(args, "--no-password", "--dbname="+dsn)...)
	dump.Env = append(os.Environ(), env...)
	var sql, problems bytes.Buffer
	dump.Stdout, dump.Stderr = &sql, &problems
	if err := dump.Run(); err != nil {
		return fmt.Errorf("pg_dump of %q: %w: %s", db, err, strings.TrimSpace(problems.String()))
	}
	load := exec.CommandContext(ctx, filepath.Join(c.VDB.Bin, "psql"), "-X", "-q", "-d", db)
	load.Env = append(append(os.Environ(), c.VDB.ScriptEnv()...), "PGOPTIONS=-c client_min_messages=warning")
	var errs bytes.Buffer
	load.Stdin, load.Stderr = &sql, &errs
	if err := load.Run(); err != nil {
		return fmt.Errorf("psql on %q: %w: %s", db, err, strings.TrimSpace(errs.String()))
	}
	for _, line := range strings.Split(errs.String(), "\n") {
		if strings.Contains(line, "ERROR:") {
			log.Warn("not copied", "err", line[strings.Index(line, "ERROR:"):])
		}
	}
	return nil
}

// matviews marks the materialized views the Source has filled as filled: their
// rows are read from the Source like a table's.
func (c *Copier) matviews(ctx context.Context, src *pgx.Conn, db string) error {
	rows, err := src.Query(ctx, "SELECT quote_ident(schemaname) || '.' || quote_ident(matviewname) FROM pg_matviews WHERE ispopulated")
	if err != nil {
		return err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return err
	}
	for _, n := range names {
		if err := c.VDB.Exec(ctx, db, "UPDATE pg_class SET relispopulated = true WHERE oid = to_regclass("+literal(n)+")"); err != nil {
			return err
		}
	}
	return nil
}

type sequence struct {
	Name                      string
	Last, Increment, Min, Max int64
}

// next is where a sequence starts in VDB: a gap above the Source's position,
// and at most a tenth of what is left, so that ids do not collide with rows the
// Source adds later.
func next(s sequence, gap int64) int64 {
	step := s.Increment
	var room int64
	if step > 0 {
		room = (s.Max - s.Last) / 10
	} else {
		room = (s.Last - s.Min) / 10
		step = -step
	}
	if gap > room {
		gap = room
	}
	gap -= gap % step
	if s.Increment < 0 {
		return s.Last - gap
	}
	return s.Last + gap
}

func (c *Copier) sequences(ctx context.Context, src *pgx.Conn, db string) error {
	rows, err := src.Query(ctx, `SELECT quote_ident(schemaname) || '.' || quote_ident(sequencename),
		coalesce(last_value, start_value), increment_by, min_value, max_value FROM pg_sequences`)
	if err != nil {
		return err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[sequence])
	if err != nil {
		return err
	}
	var q strings.Builder
	for _, s := range all {
		fmt.Fprintf(&q, "SELECT setval(%s, %d) WHERE to_regclass(%s) IS NOT NULL;\n", literal(s.Name), next(s, c.SequenceGap), literal(s.Name))
	}
	if q.Len() == 0 {
		return nil
	}
	return c.VDB.Exec(ctx, db, q.String())
}

// harmless are the settings of a database or role that change how statements
// behave without reaching outside them.
var harmless = map[string]bool{
	"search_path": true, "statement_timeout": true, "lock_timeout": true, "idle_in_transaction_session_timeout": true,
	"timezone": true, "datestyle": true, "intervalstyle": true, "default_transaction_isolation": true,
	"default_transaction_read_only": true, "extra_float_digits": true, "work_mem": true, "client_encoding": true,
	"bytea_output": true, "xmlbinary": true, "default_text_search_config": true, "lc_monetary": true,
	"lc_numeric": true, "lc_time": true, "lc_messages": true,
}

// Setting gives the statement that applies one name=value of pg_db_role_setting,
// or "" for a setting VDB does not copy.
func Setting(target, setting string) string {
	name, value, ok := strings.Cut(setting, "=")
	if !ok || !harmless[strings.ToLower(name)] {
		return ""
	}
	if strings.ToLower(name) != "search_path" { // a list, already written as SQL
		value = literal(value)
	} else if value == "" {
		value = "''"
	}
	return "ALTER " + target + " SET " + name + " = " + value + ";\n"
}

// settings copies the database's own settings, its grants and the settings of
// roles in it.
func (c *Copier) settings(ctx context.Context, src *pgx.Conn, db string) error {
	rows, err := src.Query(ctx, `SELECT coalesce(r.rolname, ''), unnest(s.setconfig) FROM pg_db_role_setting s
		LEFT JOIN pg_roles r ON r.oid = s.setrole WHERE s.setdatabase = (SELECT oid FROM pg_database WHERE datname = current_database())`)
	if err != nil {
		return err
	}
	type kv struct{ Role, Setting string }
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[kv])
	if err != nil {
		return err
	}
	for _, s := range all {
		target := "DATABASE " + ident(db)
		if s.Role != "" {
			target = "ROLE " + ident(s.Role) + " IN DATABASE " + ident(db)
		}
		if q := Setting(target, s.Setting); q != "" {
			if err := c.VDB.Exec(ctx, "template1", q); err != nil {
				slog.Warn("a setting was not copied", "pkg", "schema", "database", db, "err", err)
			}
		}
	}
	rows, err = src.Query(ctx, `SELECT coalesce(r.rolname, 'public'), a.privilege_type, a.is_grantable
		FROM pg_database d, aclexplode(d.datacl) a LEFT JOIN pg_roles r ON r.oid = a.grantee
		WHERE d.datname = current_database()`)
	if err != nil {
		return err
	}
	type grant struct {
		Role, Privilege string
		Option          bool
	}
	grants, err := pgx.CollectRows(rows, pgx.RowToStructByPos[grant])
	if err != nil || len(grants) == 0 { // none: the defaults
		return err
	}
	q := "REVOKE ALL ON DATABASE " + ident(db) + " FROM PUBLIC;\n"
	for _, g := range grants {
		to := "PUBLIC"
		if g.Role != "public" {
			to = ident(g.Role)
		}
		q += "GRANT " + g.Privilege + " ON DATABASE " + ident(db) + " TO " + to
		if g.Option {
			q += " WITH GRANT OPTION"
		}
		q += ";\n"
	}
	return c.VDB.Exec(ctx, "template1", q)
}

// versions reads the collation versions a database depends on.
const versions = `SELECT 'database', coalesce(pg_database_collation_actual_version(oid), '') FROM pg_database WHERE datname = current_database() AND datlocprovider <> 'b' AND datcollate NOT IN ('C', 'POSIX')
	UNION SELECT c.collname, coalesce(pg_collation_actual_version(c.oid), '') FROM pg_attribute a JOIN pg_class r ON r.oid = a.attrelid
		JOIN pg_collation c ON c.oid = a.attcollation WHERE r.relkind IN ('r', 'm', 'p') AND c.collprovider <> 'b'
		AND c.collname NOT IN ('default', 'C', 'POSIX') AND r.relnamespace NOT IN ('pg_catalog'::regnamespace, 'information_schema'::regnamespace)`

func (c *Copier) collationsDiffer(ctx context.Context, src *pgx.Conn, db string) (bool, error) {
	vdb, err := c.VDB.Connect(ctx, db)
	if err != nil {
		return false, err
	}
	defer vdb.Close(ctx)
	read := func(conn *pgx.Conn) (map[string]string, error) {
		out := map[string]string{}
		rows, err := conn.Query(ctx, versions)
		if err != nil {
			return nil, err
		}
		var name, version string
		_, err = pgx.ForEachRow(rows, []any{&name, &version}, func() error { out[name] = version; return nil })
		return out, err
	}
	there, err := read(src)
	if err != nil {
		return false, err
	}
	here, err := read(vdb)
	if err != nil {
		return false, err
	}
	for name, v := range there {
		if here[name] != v {
			return true, nil
		}
	}
	return false, nil
}

// Fingerprint changes when the Source's schema does.
func Fingerprint(ctx context.Context, src *pgx.Conn) (string, error) {
	var sum string
	err := src.QueryRow(ctx, `SELECT md5(coalesce(string_agg(x, E'\n' ORDER BY x), '')) FROM (
		SELECT concat_ws(' ', 'column', a.attrelid::regclass, c.relkind, a.attnum, a.attname, format_type(a.atttypid, a.atttypmod), a.attnotnull, a.attisdropped, pg_get_expr(d.adbin, d.adrelid)) AS x
			FROM pg_attribute a JOIN pg_class c ON c.oid = a.attrelid LEFT JOIN pg_attrdef d ON d.adrelid = a.attrelid AND d.adnum = a.attnum
			WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f') AND a.attnum > 0 AND c.relnamespace NOT IN ('pg_catalog'::regnamespace, 'information_schema'::regnamespace)
		UNION ALL SELECT 'index ' || pg_get_indexdef(indexrelid) FROM pg_index WHERE indrelid >= 16384
		UNION ALL SELECT 'constraint ' || conrelid::regclass || ' ' || pg_get_constraintdef(oid) FROM pg_constraint WHERE conrelid >= 16384
		UNION ALL SELECT 'view ' || oid::regclass || ' ' || pg_get_viewdef(oid) FROM pg_class WHERE relkind IN ('v', 'm') AND oid >= 16384
		UNION ALL SELECT concat_ws(' ', 'function', p.oid::regprocedure, md5(p.prosrc)) FROM pg_proc p WHERE p.oid >= 16384
		UNION ALL SELECT 'policy ' || concat_ws(' ', polrelid::regclass, polname, pg_get_expr(polqual, polrelid), pg_get_expr(polwithcheck, polrelid)) FROM pg_policy
		UNION ALL SELECT 'trigger ' || pg_get_triggerdef(oid) FROM pg_trigger WHERE NOT tgisinternal) all_of_it`).Scan(&sum)
	return sum, err
}
