// Command steps runs the cases below on VDB for MySQL or VDB for Postgres,
// each on its own connection, and prints what the client saw and what the
// probe plugin was told. compare.py puts the two outputs side by side.
//
// usage: steps mysql|postgres DSN PROBE_LOG SOURCE_DSN     the last part of a DSN is the database
package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
)

type kase struct {
	name string
	user string
	// Statements. "prepare: " runs one through a prepared statement. A pair
	// "mysql: " and "postgres: " is the same step in two dialects. "source: "
	// changes the Source itself, as its other users do.
	run []string
}

// The Source has t (id key, v text, n int without index) with ids 1 to 10, and
// u (id key, k int unique) with ids 1 to 10 and k = id * 10. Row 2 of t says
// secret and row 3 private. A case leaves its changes for the next ones.
var cases = []kase{
	{"open and close a connection", "", nil},
	{"a statement without a table", "", []string{"SELECT 1"}},
	{"read a table", "", []string{"SELECT id, v, n FROM t ORDER BY id"}},
	{"read one row by key", "", []string{"SELECT * FROM t WHERE id = 5"}},
	{"read some columns", "", []string{"SELECT v FROM t WHERE id = 5"}},
	{"a prepared statement, run twice", "", []string{"prepare 2: SELECT * FROM t WHERE id = 5"}},
	{"insert", "", []string{"INSERT INTO t VALUES (21, 'new', 21)"}},
	{"insert three rows", "", []string{"INSERT INTO t VALUES (22, 'a', 1), (23, 'b', 2), (24, 'c', 3)"}},
	{"update a Source row", "", []string{"UPDATE t SET n = 100 WHERE id = 1"}},
	{"update it again", "", []string{"UPDATE t SET n = 101 WHERE id = 1"}},
	{"update that changes nothing", "", []string{"UPDATE t SET n = n WHERE id = 1"}},
	{"update a key", "", []string{"UPDATE t SET id = 25 WHERE id = 24"}},
	{"delete a Source row", "", []string{"DELETE FROM t WHERE id = 10"}},
	{"delete a row of VDB", "", []string{"DELETE FROM t WHERE id = 25"}},
	{"read after changes", "", []string{"SELECT id, v, n FROM t ORDER BY id"}},
	{"a transaction that commits", "", []string{"BEGIN", "INSERT INTO t VALUES (31, 'x', 1)", "UPDATE t SET n = 2 WHERE id = 31", "COMMIT"}},
	{"a transaction that rolls back", "", []string{"BEGIN", "UPDATE t SET n = 3 WHERE id = 31", "ROLLBACK"}},
	{"a transaction without a change", "", []string{"BEGIN", "SELECT * FROM t WHERE id = 31", "COMMIT"}},
	{"a transaction that touches no table", "", []string{"BEGIN", "SELECT 1", "COMMIT"}},
	{"a savepoint", "", []string{"BEGIN", "INSERT INTO t VALUES (32, 'x', 1)", "SAVEPOINT s", "DELETE FROM t WHERE id = 31", "ROLLBACK TO SAVEPOINT s", "COMMIT"}},
	{"a client that leaves in a transaction", "", []string{"BEGIN", "UPDATE t SET n = 4 WHERE id = 31"}},
	{"a statement that does not parse", "", []string{"SELEKT 1"}},
	{"a table that does not exist", "", []string{"SELECT * FROM nothing"}},

	{"a duplicate of a Source row's key", "", []string{"INSERT INTO t VALUES (4, 'dup', 0)"}},
	{"a duplicate of a VDB row's key", "", []string{"INSERT INTO t VALUES (31, 'dup', 0)"}},
	{"the second of two rows is a duplicate", "", []string{"INSERT INTO t VALUES (33, 'ok', 0), (31, 'dup', 0)"}},
	{"a duplicate in a second unique index, of a Source row", "", []string{"INSERT INTO u VALUES (41, 50)"}},
	{"a second unique index, of a VDB row", "", []string{"INSERT INTO u VALUES (42, 1000)", "INSERT INTO u VALUES (43, 1000)"}},
	{"an update that makes a duplicate", "", []string{"UPDATE u SET k = 1000 WHERE id = 2"}},
	{"insert or update, on a Source row", "", []string{
		"mysql: INSERT INTO u VALUES (3, 77) ON DUPLICATE KEY UPDATE k = 77", "postgres: INSERT INTO u VALUES (3, 77) ON CONFLICT (id) DO UPDATE SET k = 77"}},
	{"insert or ignore, on a Source row", "", []string{
		"mysql: INSERT IGNORE INTO u VALUES (4, 78)", "postgres: INSERT INTO u VALUES (4, 78) ON CONFLICT DO NOTHING"}},

	{"masked on the way from the Source", "", []string{"SELECT * FROM t WHERE id = 2"}},
	{"masked after the merge", "", []string{"SELECT * FROM t WHERE id = 3"}},
	{"a condition on a masked value", "", []string{"SELECT * FROM t WHERE v = 'masked'", "SELECT * FROM t WHERE v = 'secret'"}},
	{"change another column of the masked rows", "", []string{"UPDATE t SET n = 5 WHERE id = 2", "UPDATE t SET n = 5 WHERE id = 3", "SELECT id, v, n FROM t WHERE id = 2", "SELECT id, v, n FROM t WHERE id = 3"}},
	{"a plugin changes what is written", "", []string{"INSERT INTO t VALUES (51, 'raw', 1)", "UPDATE t SET v = 'raw egg' WHERE id = 5", "SELECT * FROM t WHERE id = 51", "SELECT * FROM t WHERE id = 5"}},
	{"a plugin refuses a row", "", []string{"INSERT INTO t VALUES (52, 'refuse_row', 1)", "UPDATE t SET v = 'refuse_row' WHERE id = 6", "SELECT count(*) FROM t WHERE id = 52", "SELECT * FROM t WHERE id = 6"}},
	{"a plugin replaces the text of a statement", "", []string{"SELECT 'swap_me' AS x", "INSERT INTO t VALUES (53, 'swap_me', 1)", "SELECT * FROM t WHERE id = 53"}},
	{"a replaced statement of another kind", "", []string{"UPDATE t SET v = 'x swap_me' WHERE id = 53", "SELECT * FROM t WHERE id = 53"}},
	{"two statements in one text", "", []string{"postgres: SELECT 'swap_me' AS a; SELECT 'swap_me again' AS b"}},
	{"a replaced prepared statement", "", []string{"prepare 2: SELECT 'swap_me' AS x"}},
	{"a plugin refuses a statement", "", []string{"SELECT 'refuse_query' AS x", "SELECT 1"}},
	{"a plugin refuses a transaction", "", []string{"SELECT 'refuse_begin' AS x", "SELECT * FROM t WHERE id = 7", "SELECT * FROM t WHERE id = 7"}},
	{"a plugin refuses a commit", "", []string{"BEGIN", "INSERT INTO t VALUES (54, 'refuse_commit', 1)", "COMMIT", "SELECT count(*) FROM t WHERE id = 54"}},
	{"a plugin refuses a login", "refused", []string{"SELECT 1"}},

	{"the Source gains a row with the key of a VDB row", "", []string{"INSERT INTO t VALUES (60, 'VDB', 1)", "source: INSERT INTO t VALUES (60, 'Source', 2)", "SELECT * FROM t WHERE id = 60", "SELECT * FROM t WHERE n < 3"}},

	{"a table of VDB's own", "", []string{"CREATE TABLE own (id int PRIMARY KEY, v varchar(20))", "INSERT INTO own VALUES (1, 'raw')", "UPDATE own SET v = 'b' WHERE id = 1", "SELECT id, v FROM own", "DELETE FROM own WHERE id = 1"}},
	{"add a column to a Source table", "", []string{"ALTER TABLE u ADD COLUMN extra int", "SELECT id, k, extra FROM u WHERE id = 1"}},
	{"a view", "", []string{"CREATE VIEW small AS SELECT id FROM t WHERE id < 3", "SELECT count(*) FROM small", "DROP VIEW small"}},
	{"a view that fails", "", []string{"CREATE VIEW small AS SELECT id FROM nothing"}},
	{"a function", "", []string{"mysql: CREATE FUNCTION f_one() RETURNS int DETERMINISTIC RETURN 1", "postgres: CREATE FUNCTION f_one() RETURNS int LANGUAGE sql AS 'SELECT 1'", "SELECT f_one()", "DROP FUNCTION f_one"}},
	{"a procedure", "", []string{"mysql: CREATE PROCEDURE noop() BEGIN END", "postgres: CREATE PROCEDURE noop() LANGUAGE sql AS ''", "DROP PROCEDURE noop"}},
	{"a trigger", "", []string{"postgres: CREATE FUNCTION same() RETURNS trigger LANGUAGE plpgsql AS 'BEGIN RETURN new; END'",
		"mysql: CREATE TRIGGER keep BEFORE INSERT ON own FOR EACH ROW SET new.v = new.v", "postgres: CREATE TRIGGER keep BEFORE INSERT ON own FOR EACH ROW EXECUTE FUNCTION same()",
		"mysql: DROP TRIGGER keep", "postgres: DROP TRIGGER keep ON own"}},
	{"add an index", "", []string{"CREATE INDEX own_v ON own (v)"}},
	{"rename a table", "", []string{"ALTER TABLE own RENAME TO mine", "INSERT INTO mine VALUES (2, 'b')", "ALTER TABLE mine RENAME TO own"}},
	{"a new table that is rolled back", "", []string{"postgres: BEGIN", "postgres: CREATE TABLE gone (id int PRIMARY KEY)", "postgres: INSERT INTO gone VALUES (1)", "postgres: ROLLBACK"}},
	{"DELETE without a condition", "", []string{"DELETE FROM t", "SELECT count(*) FROM t"}},
	{"TRUNCATE", "", []string{"TRUNCATE TABLE u", "SELECT count(*) FROM u"}},
	{"drop a table", "", []string{"DROP TABLE own"}},
}

// With LIMITS=1 these run instead, on a VDB that may store 200 kB and whose Source
// snapshots expire after 300 ms without a request (VDB for MySQL looks every 5 s), or before a statement when they are 1 s old.
var limits = []kase{
	{"a snapshot that is idle for too long", "", []string{"mysql: SET SESSION TRANSACTION ISOLATION LEVEL REPEATABLE READ", "postgres: SET default_transaction_isolation = 'repeatable read'",
		"BEGIN", "SELECT * FROM t WHERE id = 5", "pause 11s", "SELECT * FROM t WHERE id = 6", "ROLLBACK", "SELECT * FROM t WHERE id = 6"}},
	{"a snapshot that is too old", "", []string{"mysql: SET SESSION TRANSACTION ISOLATION LEVEL REPEATABLE READ", "postgres: SET default_transaction_isolation = 'repeatable read'",
		"BEGIN", "SELECT * FROM t WHERE id = 1", "pause 200ms", "SELECT * FROM t WHERE id = 2", "pause 200ms", "SELECT * FROM t WHERE id = 3", "pause 200ms", "SELECT * FROM t WHERE id = 4",
		"pause 200ms", "SELECT * FROM t WHERE id = 5", "pause 250ms", "SELECT * FROM t WHERE id = 6", "ROLLBACK"}},
	{"more changed rows than VDB may store", "", fill()},
	{"more locks than PostgreSQL has room for", "", []string{"postgres: SELECT count(pg_advisory_xact_lock(g)) FROM generate_series(1, 300000) g"}},
}

func fill() (out []string) {
	for i := range 30 {
		out = append(out, fmt.Sprintf("quiet: INSERT INTO big SELECT id + %d, '%s' FROM t WHERE id <= 10", 100*i, strings.Repeat("x", 1000)))
	}
	return append([]string{"CREATE TABLE big (id int PRIMARY KEY, v varchar(1000))"}, append(out, "INSERT INTO big VALUES (9999, 'last')")...)
}

type client interface {
	run(stmt string, prepared int) string
	close()
}

func main() {
	kind, dsn, path := os.Args[1], os.Args[2], os.Args[3]
	logged := &tail{path: path}
	section("server start", nil, logged.read())
	if os.Getenv("LIMITS") != "" {
		cases = limits
	}
	for _, c := range cases {
		user := c.user
		if user == "" {
			user = "test_admin"
		}
		var seen []string
		cl, err := open(kind, strings.ReplaceAll(dsn, "USER", user))
		if err != nil {
			seen = append(seen, "login: refused")
		} else {
			for _, s := range c.run {
				if rest, ok := strings.CutPrefix(s, "mysql: "); ok {
					if kind != "mysql" {
						continue
					}
					s = rest
				} else if rest, ok := strings.CutPrefix(s, "postgres: "); ok {
					if kind != "postgres" {
						continue
					}
					s = rest
				}
				if rest, ok := strings.CutPrefix(s, "source: "); ok {
					src, err := open(kind, os.Args[4])
					if err != nil {
						log.Fatal(err)
					}
					seen = append(seen, s+"  =>  "+src.run(rest, 0))
					src.close()
					continue
				}
				if wait, ok := strings.CutPrefix(s, "pause "); ok {
					d, err := time.ParseDuration(wait)
					if err != nil {
						log.Fatal(err)
					}
					time.Sleep(d)
					continue
				}
				if rest, ok := strings.CutPrefix(s, "quiet: "); ok { // only the first refusal is shown
					if out := cl.run(rest, 0); !strings.HasPrefix(out, "ERROR") {
						continue
					} else {
						seen = append(seen, "a further insert  =>  "+out)
						break
					}
				}
				n := 0
				if rest, ok := strings.CutPrefix(s, "prepare 2: "); ok {
					s, n = rest, 2
				}
				seen = append(seen, s+"  =>  "+cl.run(s, n))
			}
			cl.close()
		}
		section(c.name, seen, logged.read())
	}
}

func section(name string, seen, told []string) {
	fmt.Printf("## %s\n", name)
	for _, s := range seen {
		fmt.Println("client " + s)
	}
	for _, s := range told {
		fmt.Println("plugin " + s)
	}
}

// tail reads what the log has gained, once it has been quiet for a while:
// events come in the background, and the close of a connection last.
type tail struct {
	path string
	at   int64
}

func (t *tail) read() []string {
	size := int64(-1)
	for quiet := 0; quiet < 4; quiet++ {
		time.Sleep(50 * time.Millisecond)
		if st, err := os.Stat(t.path); err == nil && st.Size() != size {
			size, quiet = st.Size(), 0
		}
	}
	f, err := os.Open(t.path)
	if err != nil {
		log.Fatal(err)
	}
	defer f.Close()
	if _, err := f.Seek(t.at, 0); err != nil {
		log.Fatal(err)
	}
	var out []string
	s := bufio.NewScanner(f)
	s.Buffer(nil, 64<<20)
	for s.Scan() {
		out = append(out, s.Text())
		t.at += int64(len(s.Bytes())) + 1
	}
	return out
}

func open(kind, dsn string) (client, error) {
	ctx := context.Background()
	if kind == "postgres" {
		c, err := pgconn.Connect(ctx, dsn)
		return pg{c}, err
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	c, err := db.Conn(ctx)
	return my{db, c}, err
}

type pg struct{ c *pgconn.PgConn }

func (p pg) close() { _ = p.c.Close(context.Background()) }
func (p pg) run(q string, prepared int) string {
	ctx := context.Background()
	if prepared == 0 {
		rs, err := p.c.Exec(ctx, q).ReadAll()
		if err != nil {
			return failed(err)
		}
		out := ""
		for _, r := range rs {
			out += show(r.Rows, r.CommandTag.RowsAffected(), r.CommandTag.Select())
		}
		return out
	}
	if _, err := p.c.Prepare(ctx, "s", q, nil); err != nil {
		return failed(err)
	}
	out := ""
	for range prepared {
		r := p.c.ExecPrepared(ctx, "s", nil, nil, nil).Read()
		if r.Err != nil {
			return failed(r.Err)
		}
		out += show(r.Rows, r.CommandTag.RowsAffected(), r.CommandTag.Select()) + " "
	}
	return out
}

type my struct {
	db *sql.DB
	c  *sql.Conn
}

func (m my) close() { _ = m.c.Close(); _ = m.db.Close() }
func (m my) run(q string, prepared int) string {
	ctx := context.Background()
	query := func() (*sql.Rows, error) { return m.c.QueryContext(ctx, q) }
	if prepared > 0 {
		st, err := m.c.PrepareContext(ctx, q)
		if err != nil {
			return failed(err)
		}
		defer st.Close()
		query = func() (*sql.Rows, error) { return st.QueryContext(ctx) }
	}
	out := ""
	for range max(prepared, 1) {
		if w := strings.Fields(q)[0]; w != "SELECT" {
			r, err := m.c.ExecContext(ctx, q)
			if err != nil {
				return failed(err)
			}
			n, _ := r.RowsAffected()
			out += show(nil, n, false)
			continue
		}
		rs, err := query()
		if err != nil {
			return failed(err)
		}
		cols, _ := rs.Columns()
		var rows [][][]byte
		for rs.Next() {
			row, at := make([][]byte, len(cols)), make([]any, len(cols))
			for i := range row {
				at[i] = &row[i]
			}
			if err := rs.Scan(at...); err != nil {
				return failed(err)
			}
			rows = append(rows, row)
		}
		if err := rs.Err(); err != nil {
			return failed(err)
		}
		out += show(rows, 0, true)
		if prepared > 0 {
			out += " "
		}
	}
	return out
}

func failed(err error) string { return "ERROR " + err.Error() }

func show(rows [][][]byte, n int64, isRows bool) string {
	if !isRows {
		return fmt.Sprintf("ok, %d rows", n)
	}
	all := []string{}
	for _, r := range rows {
		vs := make([]string, len(r))
		for i, v := range r {
			vs[i] = string(v)
			if v == nil {
				vs[i] = "NULL"
			}
		}
		all = append(all, strings.Join(vs, ","))
	}
	b, _ := json.Marshal(all)
	return string(b)
}
