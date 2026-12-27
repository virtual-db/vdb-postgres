// Command speed measures what the prototype's two kinds of message cost: the
// question which Source rows are hidden, asked once per batch read, and the
// steps that store each changed row (spike S2). Every statement also runs on a
// plain PostgreSQL that holds a full copy of the rows, and must give the same
// answer there.
package main

import (
	"context"
	"encoding/csv"
	"flag"
	"fmt"
	"log"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

var (
	ctx    = context.Background()
	out    *csv.Writer
	mirror string
	plans  *os.File
	single = flag.Int("single", 1000, "single-row statements per measurement")
)

// Both systems run without parallel query and bitmap scans, which VDB tables do
// not have, so that both use the same plans.
const settings = " options='-c max_parallel_workers_per_gather=0 -c enable_bitmapscan=off'"

const table = `CREATE TABLE t (id int PRIMARY KEY, a int NOT NULL, b text NOT NULL, c timestamptz);
	CREATE INDEX t_a ON t (a)`

func fill(rows int) string {
	return fmt.Sprintf(`INSERT INTO t SELECT i, i %% 1000, 'name of row number ' || i, '2026-01-01Z'::timestamptz + i * interval '1 minute'
		FROM generate_series(1, %d) i`, rows)
}

type system struct {
	name string
	c    *pgx.Conn
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func connect(dsn string) *pgx.Conn {
	c, err := pgx.Connect(ctx, dsn+settings)
	must(err)
	return c
}

func run(c *pgx.Conn, sql string) {
	_, err := c.Exec(ctx, sql, pgx.QueryExecModeSimpleProtocol)
	if err != nil {
		log.Fatalf("%v: %s", err, sql)
	}
}

// counts reads the engine's counters: messages and nanoseconds by kind.
func (s system) counts() map[string][2]int64 {
	m := map[string][2]int64{}
	if s.name != "vdb" {
		return m
	}
	var text string
	must(s.c.QueryRow(ctx, "SELECT vdb_requests()").Scan(&text))
	for _, f := range strings.Fields(text) {
		var n, ns int64
		name, rest, _ := strings.Cut(f, "=")
		_, err := fmt.Sscanf(rest, "%d/%d", &n, &ns)
		must(err)
		m[name] = [2]int64{n, ns}
	}
	return m
}

// measure times f and writes one line per run: the time, the rows it is about,
// and the messages and milliseconds of each kind that VDB used for it.
func (s system) measure(rows, delta int, test string, no, about int, f func()) {
	before := s.counts()
	from := time.Now()
	f()
	ms := float64(time.Since(from).Microseconds()) / 1000
	after := s.counts()
	kinds := []string{}
	for k, v := range after {
		n, ns := v[0]-before[k][0], v[1]-before[k][1]
		if n > 0 {
			kinds = append(kinds, fmt.Sprintf("%s=%d/%.2f", k, n, float64(ns)/1e6))
		}
	}
	sort.Strings(kinds)
	must(out.Write([]string{strconv.Itoa(rows), strconv.Itoa(delta), test, s.name, strconv.Itoa(no), strconv.Itoa(about),
		fmt.Sprintf("%.2f", ms), strings.Join(kinds, " ")}))
	out.Flush()
}

func (s system) reset(rows int) {
	run(s.c, "DROP TABLE IF EXISTS t")
	if s.name == "plain" {
		run(s.c, "CREATE TABLE t (id int NOT NULL, a int NOT NULL, b text NOT NULL, c timestamptz)")
		run(s.c, fill(rows))
		run(s.c, "ALTER TABLE t ADD PRIMARY KEY (id); CREATE INDEX t_a ON t (a)")
		run(s.c, "VACUUM ANALYZE t")
		return
	}
	run(s.c, table)
	run(s.c, mirror)
	run(s.c, "SELECT count(*) FROM t") // the planner's row count is read from the Source once
}

func (s system) value(sql string) string {
	var v string
	must(s.c.QueryRow(ctx, sql, pgx.QueryExecModeSimpleProtocol).Scan(&v))
	return v
}

func same(where string, a, b string) {
	if a != b {
		log.Fatalf("WRONG RESULT, %s: plain %s, vdb %s", where, a, b)
	}
}

const contents = "SELECT count(*) || ' ' || sum(a) || ' ' || sum(id::bigint) || ' ' || sum(hashtext(b)::bigint) || ' ' || max(c) FROM t"

func main() {
	source := flag.String("source", "", "the Source, as a superuser, without dbname")
	vdb := flag.String("vdb", "", "VDB, without dbname")
	mirrorFile := flag.String("mirror", "", "mirror.sql")
	dir := flag.String("out", "", "directory for the results")
	size := flag.String("rows", "100000,250000,500000", "rows on the Source")
	runs := flag.Int("runs", 5, "runs of each read")
	writes := flag.Int("writes", 3, "runs of each write")
	flag.Parse()
	b, err := os.ReadFile(*mirrorFile)
	must(err)
	mirror = string(b)
	f, err := os.Create(*dir + "/raw.csv")
	must(err)
	out = csv.NewWriter(f)
	must(out.Write([]string{"source_rows", "changed_rows", "test", "system", "run", "rows_concerned", "ms", "vdb_messages (kind=number/ms)"}))
	plans, err = os.Create(*dir + "/plans.txt")
	must(err)

	admin := connect(*source + " dbname=postgres")
	run(admin, "DROP DATABASE IF EXISTS plain")
	run(admin, "CREATE DATABASE plain")
	src := connect(*source + " dbname=app")
	both := []system{{"plain", connect(*source + " dbname=plain")}, {"vdb", connect(*vdb + " dbname=app")}}
	for _, z := range strings.Split(*size, ",") {
		n, err := strconv.Atoi(z)
		must(err)
		began := time.Now()
		run(src, "DROP TABLE IF EXISTS t; "+table)
		run(src, fill(n))
		run(src, "VACUUM ANALYZE t")
		original := system{"source", src}.value(contents)
		for _, d := range []int{0, 1000, 10000, n / 2} {
			reads(both, n, d, *runs)
		}
		log.Printf("%d rows: reads took %s", n, time.Since(began).Round(time.Second))
		began = time.Now()
		for i := 1; i <= *writes; i++ {
			change(both, n, i)
		}
		log.Printf("%d rows: writes took %s", n, time.Since(began).Round(time.Second))
		same("the Source itself", original, system{"source", src}.value(contents))
	}
}

func reads(both []system, n, delta, runs int) {
	for _, s := range both {
		s.reset(n)
		if delta > 0 {
			run(s.c, fmt.Sprintf("UPDATE t SET a = a + 1 WHERE id %% %d = 0", n/delta))
		}
	}
	same("contents", both[0].value(contents), both[1].value(contents))
	step := n / *single
	tests := []struct {
		name, sql string
		about     int
	}{
		{"scan", "SELECT count(*) || ' ' || sum(a) FROM t", n},
		{"range", fmt.Sprintf("SELECT count(*) || ' ' || sum(a) FROM t WHERE id BETWEEN %d AND %d", n/2, n/2+9999), 10000},
		{"join", fmt.Sprintf("SELECT count(*) || ' ' || sum(t.a) FROM generate_series(1, %d) g JOIN t ON t.id = g * %d", *single, step), *single},
	}
	for _, s := range both {
		run(s.c, "SET enable_hashjoin = off; SET enable_mergejoin = off")
		for _, t := range tests {
			rows, err := s.c.Query(ctx, "EXPLAIN (COSTS OFF) "+t.sql, pgx.QueryExecModeSimpleProtocol)
			must(err)
			lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
			must(err)
			fmt.Fprintf(plans, "-- %d rows, %d changed, %s, %s\n%s\n", n, delta, t.name, s.name, strings.Join(lines, "\n"))
		}
	}
	for i := 1; i <= runs; i++ {
		for _, t := range tests {
			var got [2]string
			for j, s := range both {
				s.measure(n, delta, t.name, i, t.about, func() { got[j] = s.value(t.sql) })
			}
			same(t.name, got[0], got[1])
		}
		var got [2]int
		for j, s := range both {
			s.measure(n, delta, "lookup", i, *single, func() {
				for k := 1; k <= *single; k++ {
					var a int
					must(s.c.QueryRow(ctx, "SELECT a FROM t WHERE id = $1", k*step).Scan(&a))
					got[j] += a
				}
			})
		}
		same("lookup", strconv.Itoa(got[0]), strconv.Itoa(got[1]))
	}
}

func change(both []system, n, no int) {
	for _, s := range both {
		s.reset(n)
		one := func(name string, about int, sql string) {
			s.measure(n, 0, name, no, about, func() { run(s.c, sql) })
		}
		one("update 20%", n/5, "UPDATE t SET a = a + 1 WHERE id % 5 = 0")
		one("update the same 20% again", n/5, "UPDATE t SET a = a + 1 WHERE id % 5 = 0")
		one("and again, a column without an index", n/5, "UPDATE t SET b = b || '.' WHERE id % 5 = 0")
		one("insert 20%", n/5, fmt.Sprintf("INSERT INTO t SELECT i, i %% 1000, 'name of row number ' || i, now() FROM generate_series(%d, %d) i", n+1, n+n/5))
		one("delete 5%", n/20, fmt.Sprintf("DELETE FROM t WHERE id %% 20 = 1 AND id <= %d", n))
		run(s.c, "BEGIN")
		one("update 20% in a transaction", n/5, fmt.Sprintf("UPDATE t SET a = a + 1 WHERE id %% 5 = 2 AND id <= %d", n))
		one("and roll it back", n/5, "ROLLBACK")
		each := func(name, sql string, id func(k int) int) {
			s.measure(n, 0, name, no, *single, func() {
				for k := 1; k <= *single; k++ {
					tag, err := s.c.Exec(ctx, sql, id(k))
					must(err)
					if tag.RowsAffected() != 1 {
						log.Fatalf("%s: %s changed %d rows", s.name, name, tag.RowsAffected())
					}
				}
			})
		}
		step := n / *single / 20 * 20 // keeps id % 20 the same: rows nobody has changed yet
		each("update one row, committed each time", "UPDATE t SET a = a + 1 WHERE id = $1", func(k int) int { return (k-1)*step + 3 })
		each("insert one row, committed each time", "INSERT INTO t VALUES ($1, 1, 'new', NULL)", func(k int) int { return 2*n + k })
		each("delete one row, committed each time", "DELETE FROM t WHERE id = $1", func(k int) int { return (k-1)*step + 4 })
	}
	const c = "SELECT count(*) || ' ' || sum(a) || ' ' || sum(id::bigint) || ' ' || sum(hashtext(b)::bigint) FROM t"
	same("contents after the changes", both[0].value(c), both[1].value(c))
}
