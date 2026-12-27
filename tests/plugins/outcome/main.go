// Command outcome checks that VDB for Postgres raises an event only when the
// thing has happened. Each case does something that PostgreSQL undoes or
// refuses at a late moment, and says which events must come and which must not.
//
// usage: outcome DSN PROBE_LOG
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

type kase struct {
	name string
	// Statements. "copy TABLE: " sends the lines after it. "2: " runs one on a
	// second connection. "start: " runs one in the background, "wait" waits for it.
	run         []string
	fails       bool // one of them must fail
	must, never []string
}

// The tables are those of ../tables.sql and tables.sql.
const setup = `INSERT INTO t VALUES (100, 'vdb', 0); INSERT INTO d VALUES (1, 'a'); INSERT INTO e VALUES (1, 'a'); INSERT INTO x VALUES (1); INSERT INTO f VALUES (1, 'a')`

var cases = []kase{
	{"a row is inserted", []string{"INSERT INTO t VALUES (101, 'a', 1)"}, false, []string{"inserted 101", "committed"}, nil},
	{"three rows", []string{"INSERT INTO t VALUES (102, 'a', 1), (103, 'a', 1), (104, 'a', 1)"}, false, []string{"inserted 102", "inserted 103", "inserted 104", "committed"}, nil},
	{"an update and a delete", []string{"UPDATE t SET n = 7 WHERE id = 102", "DELETE FROM t WHERE id = 103"}, false, []string{"updated 102", "deleted", "committed"}, nil},
	{"INSERT ... SELECT of 3000 rows", []string{"INSERT INTO t SELECT g, 'x', 0 FROM generate_series(10001, 13000) g"}, false, []string{"inserted 10001", "inserted 13000", "committed"}, nil},
	{"a key a VDB row has", []string{"INSERT INTO t VALUES (100, 'dup', 0)"}, true, nil, []string{"inserted 100", "committed"}},
	{"a key a Source row has", []string{"INSERT INTO t VALUES (4, 'dup', 0)"}, true, nil, []string{"inserted 4", "committed"}},
	{"the third of three rows is a duplicate", []string{"INSERT INTO t VALUES (111, 'a', 0), (112, 'a', 0), (100, 'dup', 0)"}, true, nil, []string{"inserted 100", "committed"}},
	{"the last of 3000 rows is a duplicate", []string{"INSERT INTO t SELECT CASE g WHEN 23000 THEN 100 ELSE g END, 'x', 0 FROM generate_series(20001, 23000) g"}, true, nil, []string{"inserted 100", "committed"}},
	{"an update that makes a duplicate", []string{"UPDATE t SET id = 100 WHERE id = 101"}, true, nil, []string{"updated 100", "committed"}},
	{"the same, in a savepoint", []string{"BEGIN", "INSERT INTO t VALUES (121, 'a', 0)", "SAVEPOINT s", "INSERT INTO t VALUES (100, 'dup', 0)", "ROLLBACK TO s", "INSERT INTO t VALUES (122, 'a', 0)", "COMMIT"}, true,
		[]string{"inserted 121", "inserted 122", "committed"}, []string{"inserted 100"}},
	{"the same, caught by a function", []string{"DO $$ BEGIN INSERT INTO t VALUES (131, 'a', 0); BEGIN INSERT INTO t VALUES (100, 'dup', 0); EXCEPTION WHEN unique_violation THEN NULL; END; INSERT INTO t VALUES (132, 'a', 0); END $$"}, false,
		[]string{"inserted 131", "inserted 132", "committed"}, []string{"inserted 100"}},
	{"COPY", []string{"copy t: 141,a,0\n142,a,0\n143,a,0\n"}, false, []string{"inserted 141", "inserted 142", "inserted 143", "committed"}, nil},
	{"COPY with a duplicate", []string{"copy t: 151,a,0\n152,a,0\n100,dup,0\n154,a,0\n"}, true, nil, []string{"inserted 100", "inserted 154", "committed"}},
	{"COPY with a condition", []string{"copy t where n = 1: 161,a,0\n162,a,1\n"}, false, []string{"inserted 162", "committed"}, []string{"inserted 161"}},
	{"a unique index on an expression", []string{"INSERT INTO e VALUES (2, 'b'), (3, 'A')"}, true, nil, []string{"inserted 3", "committed"}},
	{"a partial unique index", []string{"INSERT INTO e VALUES (4, 'd'), (1, 'e')"}, true, nil, []string{"inserted 1", "committed"}},
	{"COPY into that table", []string{"copy e: 5,f\n6,A\n7,g\n"}, true, nil, []string{"inserted 6", "inserted 7", "committed"}},
	{"an exclusion constraint", []string{"INSERT INTO x VALUES (2), (1)"}, true, nil, []string{"inserted 1", "committed"}},
	{"a constraint that is checked at the commit", []string{"BEGIN", "INSERT INTO d VALUES (2, 'a')", "COMMIT"}, true, []string{"inserted 2", "rolledback"}, []string{"committed"}},
	{"ON CONFLICT DO NOTHING", []string{"INSERT INTO t VALUES (100, 'dup', 0), (171, 'a', 0) ON CONFLICT DO NOTHING"}, false, []string{"inserted 171", "committed"}, []string{"inserted 100"}},
	{"ON CONFLICT DO UPDATE", []string{"INSERT INTO t VALUES (100, 'dup', 0), (172, 'a', 0) ON CONFLICT (id) DO UPDATE SET n = 9"}, false, []string{"inserted 172", "updated 100", "committed"}, []string{"inserted 100"}},
	// Both find no conflict. The first then waits inside the index expression, after its row is stored, while the second inserts the key.
	{"ON CONFLICT that loses a race", []string{"3: SELECT pg_advisory_lock(7)", "race"}, false,
		[]string{"inserted 2", "updated 1", "committed"}, []string{"inserted 1"}},
	{"a function of an index that reads a table", []string{"INSERT INTO f VALUES (2, 'b')", "INSERT INTO f VALUES (3, 'c'), (1, 'x')"}, true, []string{"inserted 2", "inserted 3", "committed", "rolledback"}, []string{"inserted 1"}},
	{"a trigger that reads a table", []string{"INSERT INTO g VALUES (1), (2)"}, false, []string{"inserted 1", "inserted 2", "committed"}, nil},
	{"a commit that PostgreSQL refuses late", []string{"BEGIN", "INSERT INTO t VALUES (181, 'a', 0)", "SELECT set_config('latefail.on', 'on', true)", "COMMIT"}, true, []string{"inserted 181"}, []string{"committed"}},
	{"the same without BEGIN", []string{"INSERT INTO t SELECT 182, set_config('latefail.on', 'on', true), 0"}, true, []string{"inserted 182"}, []string{"committed"}},
	{"the next transaction after it", []string{"INSERT INTO t VALUES (181, 'a', 0)"}, false, []string{"inserted 181", "committed"}, nil},
	{"DELETE of every row, stopped by a lock", []string{"2: BEGIN", "2: SELECT * FROM t WHERE id = 104 FOR UPDATE", "SET lock_timeout = 200", "DELETE FROM t", "RESET lock_timeout", "2: ROLLBACK"}, true, []string{"truncated", "rolledback"}, []string{"committed"}},
	{"DELETE of every row", []string{"DELETE FROM t"}, false, []string{"truncated", "committed"}, nil},
	{"a new table", []string{"CREATE TABLE n1 (id int PRIMARY KEY)", "INSERT INTO n1 VALUES (1)"}, false, []string{"changed n1", "inserted 1", "committed"}, nil},
	{"a new table that is rolled back", []string{"BEGIN", "CREATE TABLE n2 (id int PRIMARY KEY)", "INSERT INTO n2 VALUES (2)", "ROLLBACK"}, false, []string{"inserted 2", "rolledback"}, []string{"changed n2", "committed"}},
	{"one of two new tables is rolled back", []string{"BEGIN", "CREATE TABLE n3 (id int)", "SAVEPOINT s", "CREATE TABLE n4 (id int)", "ALTER TABLE n3 ADD c int", "ROLLBACK TO s", "INSERT INTO n3 VALUES (3)", "COMMIT", "INSERT INTO n3 VALUES (4)"}, false,
		[]string{"changed n3", "inserted 3", "inserted 4", "committed"}, []string{"changed n4"}},
	{"a new table whose commit PostgreSQL refuses", []string{"BEGIN", "CREATE TABLE n5 (id int)", "SELECT set_config('latefail.on', 'on', true)", "COMMIT", "CREATE TABLE n6 (id int)"}, true, []string{"changed n6"}, []string{"changed n5"}},
	{"CREATE TABLE that fails", []string{"CREATE TABLE n1 (id int)"}, true, nil, []string{"changed n1", "committed"}},
	{"ALTER TABLE that fails after it began", []string{"INSERT INTO n1 VALUES (7)", "ALTER TABLE n1 ADD c int CHECK (id < 7), ADD d int"}, true, []string{"inserted 7"}, []string{"changed n1"}},
	{"DROP TABLE that is rolled back", []string{"BEGIN", "DROP TABLE n1", "ROLLBACK", "INSERT INTO n1 VALUES (8)"}, false, []string{"inserted 8", "rolledback"}, []string{"changed n1"}},
	{"DROP TABLE", []string{"DROP TABLE n1"}, false, []string{"changed n1", "committed"}, nil},
	{"a view that is rolled back", []string{"BEGIN", "CREATE VIEW w AS SELECT 1 AS a", "ROLLBACK"}, false, nil, []string{"committed"}},
	{"a view whose commit PostgreSQL refuses", []string{"BEGIN", "CREATE VIEW w AS SELECT 1 AS a", "SELECT set_config('latefail.on', 'on', true)", "COMMIT"}, true, nil, []string{"committed"}},
	{"a view", []string{"CREATE VIEW w AS SELECT 1 AS a"}, false, []string{"committed"}, nil},
	{"a login to a database that does not exist", []string{"login nothing"}, true, nil, []string{"opened"}},
}

func main() {
	ctx := context.Background()
	conns := map[string]*pgconn.PgConn{}
	for _, n := range []string{"1", "2", "3"} {
		c, err := pgconn.Connect(ctx, os.Args[1])
		if err != nil {
			log.Fatal(err)
		}
		conns[n] = c
	}
	exec := func(n, q string) error { _, err := conns[n].Exec(ctx, q).ReadAll(); return err }
	if err := exec("1", setup); err != nil {
		log.Fatal(err)
	}
	t := &tail{path: os.Args[2]}
	t.read()
	bad := 0
	for _, c := range cases {
		var failed error
		for _, q := range c.run {
			n, err := "1", error(nil)
			if len(q) > 3 && q[1:3] == ": " {
				n, q = q[:1], q[3:]
			}
			if into, rows, ok := strings.Cut(q, ": "); ok && strings.HasPrefix(into, "copy ") {
				table, where, _ := strings.Cut(into[5:], " ")
				_, err = conns[n].CopyFrom(ctx, strings.NewReader(rows), "COPY "+table+" FROM STDIN WITH (FORMAT csv) "+where)
			} else if db, ok := strings.CutPrefix(q, "login "); ok {
				_, err = pgconn.Connect(ctx, strings.ReplaceAll(os.Args[1], "dbname=app", "dbname="+db))
			} else if q == "race" {
				err = race(exec)
			} else {
				err = exec(n, q)
			}
			if err != nil {
				failed = err
			}
		}
		_ = exec("1", "ROLLBACK")
		got := t.read()
		var wrong []string
		if (failed != nil) != c.fails {
			wrong = append(wrong, fmt.Sprintf("the client saw %v", failed))
		}
		for _, e := range c.must {
			if !slices.Contains(got, e) {
				wrong = append(wrong, "missing: "+e)
			}
		}
		for _, e := range c.never {
			if slices.Contains(got, e) {
				wrong = append(wrong, "did not happen: "+e)
			}
		}
		if len(got) > 12 {
			got = append(got[:4:4], append([]string{fmt.Sprintf("(%d more)", len(got)-8)}, got[len(got)-4:]...)...)
		}
		verdict := "ok   "
		if wrong != nil {
			verdict, bad = "WRONG", bad+1
		}
		fmt.Printf("%s %s: %s", verdict, c.name, strings.Join(got, ", "))
		if wrong != nil {
			fmt.Printf("   <- %s", strings.Join(wrong, "; "))
		}
		fmt.Println()
	}
	fmt.Printf("%d cases, %d wrong\n", len(cases), bad)
	if bad > 0 {
		os.Exit(1)
	}
}

// race makes connection 1 lose an INSERT ... ON CONFLICT to connection 2.
// The function of the index runs twice in an insert: to look for a conflict, and
// for the entry of the row, which is stored by then. The second time it waits
// for the lock that connection 3 holds.
func race(exec func(n, q string) error) error {
	if err := exec("1", "SET test.calls = 2"); err != nil {
		return err
	}
	const q = "INSERT INTO r VALUES (%d, 'k') ON CONFLICT (slow(v)) DO UPDATE SET id = %d"
	done := make(chan error, 1)
	go func() { done <- exec("1", fmt.Sprintf(q, 1, 1)) }()
	for try := 0; exec("3", "DO $$ BEGIN PERFORM FROM pg_locks WHERE locktype = 'advisory' AND NOT granted; IF NOT FOUND THEN RAISE 'no'; END IF; END $$") != nil; try++ {
		if try == 200 {
			return fmt.Errorf("connection 1 never waited")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := exec("2", fmt.Sprintf(q, 2, 2)); err != nil {
		return err
	}
	if err := exec("3", "SELECT pg_advisory_unlock(7)"); err != nil {
		return err
	}
	return <-done
}

// tail reads the events the log has gained, once it has been quiet for a while.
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
		t.at += int64(len(s.Bytes())) + 1
		var l struct {
			At      string
			Payload struct {
				Table string
				Rows  any
				New   []any
			}
		}
		if json.Unmarshal(s.Bytes(), &l) != nil {
			continue
		}
		switch l.At {
		case "event vdb.record.inserted":
			for _, r := range l.Payload.Rows.([]any) {
				out = append(out, fmt.Sprint("inserted ", r.([]any)[0]))
			}
		case "event vdb.record.updated":
			out = append(out, fmt.Sprint("updated ", l.Payload.New[0]))
		case "event vdb.schema.invalidated":
			out = append(out, "changed "+l.Payload.Table[strings.LastIndex(l.Payload.Table, ".")+1:])
		case "event vdb.record.deleted", "event vdb.table.truncated", "event vdb.transaction.committed", "event vdb.transaction.rolledback", "event vdb.connection.opened":
			out = append(out, l.At[strings.LastIndex(l.At, ".")+1:])
		}
	}
	return out
}
