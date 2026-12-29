// schema.go: the tables of one case. Every seed gets the same shapes with
// seed-chosen sizes, referential actions and session settings, created and
// filled identically on the Source and on the reference:
//
//	orc_a    integer primary key; texts in the C and the database's collation,
//	         numeric, timestamp, timestamptz, enum, domain, jsonb, double,
//	         array, bytea, uuid; a unique key; plain, expression and partial
//	         indexes
//	orc_b    a foreign key to orc_a with seed-chosen actions, deferrable for
//	         some seeds; a check constraint; a delete trigger that writes orc_log
//	orc_c    no key at all, with duplicate rows
//	orc_n    only a nullable unique key, and a foreign key to orc_a; an insert
//	         trigger that raises a notice
//	orc_d    composite primary key; an update trigger that changes the row
//	orc_g    identity primary key and a unique text
//	orc_p    partitioned by range
//	orc_s    only the Source writes it (Source-writes mode)
//	orc_av   an updatable view with a check option
//	orc_mv   a materialized view
package oracle

import (
	"fmt"
	"math/rand"
	"strings"
)

const prefix = "orc"

// Schema is one seed's tables and session settings.
type Schema struct {
	Seed                  int64
	RowsA, RowsB, RowsS   int
	OnDelete, OnUpdate    string
	Deferred              bool
	TimeZone, DateStyle   string
	IntervalStyle, Floats string
}

var words = []string{"alpha", "beta", "Gamma", "delta", "ALPHA", "x", "", "zeta ", "émile", "Ünder", "Beta", "gamma"}

const (
	rowsN = 90
	rowsG = 40
)

// NewSchema chooses a seed's sizes, actions and settings.
func NewSchema(seed int64) *Schema {
	r := rand.New(rand.NewSource(seed*31 + 7))
	pick := func(v ...string) string { return v[r.Intn(len(v))] }
	sizes := []int{120, 600, 6000} // 6000 rows cross a Source page (4096)
	return &Schema{
		Seed:          seed,
		RowsA:         sizes[r.Intn(len(sizes))],
		RowsB:         150 + r.Intn(400),
		RowsS:         60 + r.Intn(120),
		OnDelete:      pick("CASCADE", "SET NULL", "RESTRICT", "NO ACTION"),
		OnUpdate:      pick("CASCADE", "RESTRICT"),
		Deferred:      r.Intn(3) == 0,
		TimeZone:      pick("UTC", "America/New_York", "Australia/Adelaide"),
		DateStyle:     pick("ISO, MDY", "SQL, DMY", "German"),
		IntervalStyle: pick("postgres", "iso_8601"),
		Floats:        pick("1", "0"),
	}
}

// T names one of the tables: T("a") is orc_a.
func (s *Schema) T(x string) string { return prefix + "_" + x }

// Settings are the statements every client session of the seed runs first.
func (s *Schema) Settings() []string {
	return []string{
		"SET TimeZone = '" + s.TimeZone + "'",
		"SET DateStyle = '" + s.DateStyle + "'",
		"SET IntervalStyle = '" + s.IntervalStyle + "'",
		"SET extra_float_digits = " + s.Floats,
		"SET lock_timeout = '10s'",
	}
}

func str(r *rand.Rand) string {
	return "'" + words[r.Intn(len(words))] + fmt.Sprint(r.Intn(4)) + "'"
}

// DDL returns the statements that drop and create the seed's tables.
func (s *Schema) DDL() []string {
	fk := "REFERENCES orc_a (id) ON DELETE " + s.OnDelete + " ON UPDATE " + s.OnUpdate
	if s.Deferred && s.OnDelete != "RESTRICT" && s.OnUpdate != "RESTRICT" {
		fk += " DEFERRABLE INITIALLY DEFERRED"
	}
	return []string{
		"DROP MATERIALIZED VIEW IF EXISTS orc_mv",
		"DROP VIEW IF EXISTS orc_av",
		"DROP TABLE IF EXISTS orc_log, orc_n, orc_b, orc_a, orc_c, orc_d, orc_g, orc_p, orc_s CASCADE",
		"DROP FUNCTION IF EXISTS orc_count(int), orc_log_b(), orc_note_n(), orc_mark_d()",
		"DROP TYPE IF EXISTS orc_state",
		"DROP DOMAIN IF EXISTS orc_pos",
		"CREATE TYPE orc_state AS ENUM ('new', 'paid', 'void')",
		"CREATE DOMAIN orc_pos AS integer CHECK (VALUE >= 0)",
		`CREATE TABLE orc_a (id integer PRIMARY KEY, k integer NOT NULL, s text COLLATE "C", ci text, v varchar(16),
  n numeric(10,2), t timestamp(3), ts timestamptz, u integer UNIQUE, e orc_state NOT NULL DEFAULT 'new',
  j jsonb, f double precision, arr integer[], raw bytea, uu uuid, p orc_pos)`,
		"CREATE INDEX orc_a_k ON orc_a (k)",
		"CREATE INDEX orc_a_s ON orc_a (s)",
		"CREATE INDEX orc_a_ci ON orc_a (ci)",
		"CREATE INDEX orc_a_lower ON orc_a (lower(ci))",
		"CREATE INDEX orc_a_part ON orc_a (n) WHERE k < 5",
		"CREATE TABLE orc_b (id integer PRIMARY KEY, a_id integer " + fk + ", v integer NOT NULL CHECK (v >= 0), w text)",
		"CREATE INDEX orc_b_a ON orc_b (a_id)",
		"CREATE TABLE orc_log (b_id integer, v integer)",
		"CREATE FUNCTION orc_log_b() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN INSERT INTO orc_log VALUES (OLD.id, OLD.v); RETURN OLD; END'",
		"CREATE TRIGGER orc_b_del AFTER DELETE ON orc_b FOR EACH ROW EXECUTE FUNCTION orc_log_b()",
		"CREATE TABLE orc_c (x integer, y text)",
		"CREATE TABLE orc_n (u integer UNIQUE, m integer NOT NULL, a_id integer " + fk + ", w text)",
		"CREATE INDEX orc_n_m ON orc_n (m)",
		"CREATE INDEX orc_n_a ON orc_n (a_id)",
		"CREATE FUNCTION orc_note_n() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN IF NEW.m = 3 THEN RAISE NOTICE ''m is %'', NEW.m; END IF; IF NEW.m = 4 THEN RAISE WARNING ''m is %'', NEW.m; END IF; RETURN NEW; END'",
		"CREATE TRIGGER orc_n_ins BEFORE INSERT ON orc_n FOR EACH ROW EXECUTE FUNCTION orc_note_n()",
		"CREATE TABLE orc_d (g char(3) COLLATE \"C\" NOT NULL, h bigint NOT NULL, val text, PRIMARY KEY (g, h))",
		"CREATE FUNCTION orc_mark_d() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN NEW.val := NEW.val || ''~''; RETURN NEW; END'",
		"CREATE TRIGGER orc_d_upd BEFORE UPDATE ON orc_d FOR EACH ROW EXECUTE FUNCTION orc_mark_d()",
		"CREATE TABLE orc_g (id integer GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY, tag text NOT NULL UNIQUE, q integer NOT NULL)",
		"CREATE TABLE orc_p (id integer NOT NULL, k integer NOT NULL, v text, PRIMARY KEY (id, k)) PARTITION BY RANGE (k)",
		"CREATE TABLE orc_p1 PARTITION OF orc_p FOR VALUES FROM (0) TO (10)",
		"CREATE TABLE orc_p2 PARTITION OF orc_p FOR VALUES FROM (10) TO (20)",
		"CREATE TABLE orc_s (id integer PRIMARY KEY, q integer NOT NULL, r text)",
		"CREATE INDEX orc_s_q ON orc_s (q)",
		"CREATE VIEW orc_av AS SELECT id, k, s FROM orc_a WHERE k < 10 WITH CHECK OPTION",
		"CREATE MATERIALIZED VIEW orc_mv AS SELECT k, count(*) AS n FROM orc_a GROUP BY k WITH NO DATA",
		"CREATE UNIQUE INDEX orc_mv_k ON orc_mv (k)",
		"CREATE FUNCTION orc_count(who integer) RETURNS bigint LANGUAGE sql STABLE AS 'SELECT count(*) FROM orc_b WHERE a_id = who'",
	}
}

// Rows returns the statements that fill the tables, in batches.
func (s *Schema) Rows() []string {
	r := rand.New(rand.NewSource(s.Seed))
	var out []string
	batch := func(table string, vals []string) {
		for i := 0; i < len(vals); i += 500 {
			out = append(out, "INSERT INTO "+table+" VALUES "+strings.Join(vals[i:min(i+500, len(vals))], ", "))
		}
	}
	var a []string
	for i := 1; i <= s.RowsA; i++ {
		u := "NULL"
		if i%3 == 0 {
			u = fmt.Sprint(i * 7)
		}
		ts := "NULL"
		if i%4 != 0 {
			ts = fmt.Sprintf("'2026-03-%02d 12:%02d:%02d+00'", 1+r.Intn(27), r.Intn(60), r.Intn(60))
		}
		j := "NULL"
		if i%5 != 0 {
			j = fmt.Sprintf(`'{"v": %d, "w": "%s", "a": [%d]}'`, r.Intn(50), words[r.Intn(len(words))], r.Intn(5))
		}
		a = append(a, fmt.Sprintf(`(%d, %d, %s, %s, 'l%d', %d.%02d, '2026-01-%02d 10:00:%02d.%03d', %s, %s, '%s', %s, %d.1, '{%d,%d}', '\x%02x00', '00000000-0000-0000-0000-%012d', %d)`,
			i*2, r.Intn(20), str(r), str(r), r.Intn(9), r.Intn(1000), r.Intn(100), 1+r.Intn(28), r.Intn(60), r.Intn(1000),
			ts, u, []string{"new", "paid", "void"}[r.Intn(3)], j, r.Intn(100), r.Intn(9), r.Intn(9), r.Intn(256), i, r.Intn(50)))
	}
	batch("orc_a", a)
	var b []string
	for i := 1; i <= s.RowsB; i++ {
		aid := "NULL"
		if r.Intn(6) != 0 {
			aid = fmt.Sprint(2 * (1 + r.Intn(s.RowsA)))
		}
		b = append(b, fmt.Sprintf("(%d, %s, %d, 'w%d')", i, aid, r.Intn(50), r.Intn(7)))
	}
	batch("orc_b", b)
	var c, d, sv, n, g, p []string
	for i := 0; i < 60; i++ {
		x := r.Intn(6)
		c = append(c, fmt.Sprintf("(%d, 'v%d')", x, x))
	}
	batch("orc_c", c)
	for _, gg := range []string{"abc", "abd", "ABC", "b", "zz"} {
		for h := 0; h < 30; h++ {
			d = append(d, fmt.Sprintf("('%s', %d, 'val%d')", gg, int64(h)*1000003, r.Intn(20)))
		}
	}
	batch("orc_d", d)
	for i := 1; i <= s.RowsS; i++ {
		sv = append(sv, fmt.Sprintf("(%d, %d, 'r%d')", i, r.Intn(15), r.Intn(9)))
	}
	batch("orc_s", sv)
	// Every third row has no u and repeats: identical rows are told apart only
	// by how many there are.
	for i := 1; i <= rowsN; i++ {
		m := r.Intn(8)
		if i%3 == 0 {
			n = append(n, fmt.Sprintf("(NULL, %d, NULL, 'd%d')", m, m))
			continue
		}
		n = append(n, fmt.Sprintf("(%d, %d, %d, 'n%d')", i, m, 2*(1+r.Intn(s.RowsA)), r.Intn(7)))
	}
	batch("orc_n", n)
	for i := 1; i <= rowsG; i++ {
		g = append(g, fmt.Sprintf("('tag%d', %d)", i, r.Intn(10)))
	}
	out = append(out, "INSERT INTO orc_g (tag, q) VALUES "+strings.Join(g, ", "))
	for i := 1; i <= 80; i++ {
		p = append(p, fmt.Sprintf("(%d, %d, 'p%d')", i, r.Intn(20), r.Intn(9)))
	}
	batch("orc_p", p)
	return append(out, "REFRESH MATERIALIZED VIEW orc_mv", "ANALYZE")
}

// Tables lists the tables whose contents are compared.
func (s *Schema) Tables() []string {
	return []string{"orc_a", "orc_b", "orc_n", "orc_c", "orc_d", "orc_g", "orc_p", "orc_log", "orc_s", "orc_mv"}
}

// Checksum returns a statement that summarises a table's rows. orc_g's ids are
// left out: VDB's identity values start above a gap.
func (s *Schema) Checksum(table string) string {
	row := "x::text"
	if table == "orc_g" {
		row = "ROW(x.tag, x.q)::text"
	}
	return fmt.Sprintf(`SELECT count(*), md5(coalesce(string_agg(%s, E'\n' ORDER BY %s COLLATE "C"), '')) FROM %s AS x`, row, row, table)
}
