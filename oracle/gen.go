// gen.go: the generator, a deterministic list of steps for one seed. Writes
// build every state VDB's storage has (Source rows updated and deleted, new
// rows, primary-key changes, unique and foreign-key collisions, cascades,
// triggers, rows without a key, multi-table writes, ON CONFLICT, MERGE, COPY,
// writable CTEs, TRUNCATE) in autocommit statements and in transactions with
// savepoints; reads cover point, range, ordered and paged scans, aggregates,
// joins of every kind, subqueries, set operations, CTEs, window functions,
// jsonb, arrays, cursors and parameters; DDL adds and drops columns and
// indexes and makes temporary tables. In Source-writes mode the Source changes
// orc_s between steps.
package oracle

import (
	"fmt"
	"math/rand"
	"strings"
)

// Kind classifies a step.
type Kind string

const (
	Read        Kind = "read"
	Write       Kind = "write"
	DDL         Kind = "ddl"
	Tx          Kind = "tx"
	SourceWrite Kind = "source"     // run on the Source and the reference, never on VDB
	SourceDDL   Kind = "source-ddl" // run on the Source only: VDB keeps the schema it copied
)

// Step is one statement of a case.
type Step struct {
	SQL      string   `json:"sql"`
	Kind     Kind     `json:"kind"`
	Ordered  bool     `json:"ordered,omitempty"` // the statement fixes the order
	Tables   []string `json:"tables,omitempty"`  // tables a write changes
	Prepared bool     `json:"prepared,omitempty"`
	Params   []string `json:"params,omitempty"`
	Copy     string   `json:"copy,omitempty"` // data for COPY FROM STDIN
	Session  int      `json:"session,omitempty"`
}

// Options select what Generate makes.
type Options struct {
	Steps        int
	SourceWrites bool
	Prepared     float64 // share of statements run as prepared statements
}

type gen struct {
	r      *rand.Rand
	s      *Schema
	o      Options
	inTx   bool
	sp     int
	cols   int
	idx    bool
	cursor bool
	temp   bool
	wide   int
	vol    bool
	scols  int
	sNext  int
	gTag   int
}

// Generate builds a seed's steps.
func Generate(s *Schema, seed int64, o Options) []Step {
	g := &gen{r: rand.New(rand.NewSource(seed * 7919)), s: s, o: o, sNext: s.RowsS + 1, gTag: rowsG}
	var out []Step
	for len(out) < o.Steps {
		out = append(out, g.next()...)
	}
	if g.inTx {
		out = append(out, Step{SQL: "COMMIT", Kind: Tx})
	}
	for i := range out {
		if (out[i].Kind == Read || out[i].Kind == Write) && out[i].Params == nil && out[i].Copy == "" {
			out[i].Prepared = g.r.Float64() < o.Prepared
		}
	}
	return out
}

func (g *gen) next() []Step {
	switch x := g.r.Intn(100); {
	case x < 7:
		return g.tx()
	case g.o.SourceWrites && x < 15:
		return []Step{g.sourceWrite()}
	case x < 17:
		return g.ddl()
	case g.inTx && x < 22:
		return g.cursorStep()
	case x < 52:
		return g.guard(g.write())
	default:
		return g.guard(g.read())
	}
}

// guard puts most statements of a transaction behind a savepoint, so that one
// error does not end every later comparison of the transaction.
func (g *gen) guard(st Step) []Step {
	if !g.inTx || g.r.Intn(10) < 3 {
		return []Step{st}
	}
	return []Step{{SQL: "SAVEPOINT g", Kind: Tx}, st, {SQL: "ROLLBACK TO SAVEPOINT g", Kind: Tx}}[:2+g.r.Intn(8)/7]
}

func (g *gen) tx() []Step {
	switch {
	case !g.inTx:
		g.inTx, g.sp, g.cursor = true, 0, false
		return []Step{{SQL: []string{"BEGIN", "START TRANSACTION", "BEGIN ISOLATION LEVEL REPEATABLE READ", "BEGIN ISOLATION LEVEL SERIALIZABLE"}[g.r.Intn(4)], Kind: Tx}}
	case g.sp == 0 && g.r.Intn(2) == 0:
		g.sp = 1
		return []Step{{SQL: "SAVEPOINT sp1", Kind: Tx}}
	case g.sp == 1 && g.r.Intn(3) == 0:
		g.sp, g.cursor = 0, false
		return []Step{{SQL: "ROLLBACK TO SAVEPOINT sp1", Kind: Tx}}
	default:
		g.inTx, g.cursor = false, false
		return []Step{{SQL: []string{"COMMIT", "COMMIT", "ROLLBACK"}[g.r.Intn(3)], Kind: Tx}}
	}
}

func (g *gen) cursorStep() []Step {
	if !g.cursor {
		g.cursor = true
		return []Step{{SQL: fmt.Sprintf("DECLARE cur CURSOR FOR SELECT id, k, s FROM orc_a WHERE %s ORDER BY id", g.pred()), Kind: Read}}
	}
	if g.r.Intn(6) == 0 {
		g.cursor = false
		return []Step{{SQL: "CLOSE cur", Kind: Read}}
	}
	if g.r.Intn(6) == 0 {
		return []Step{{SQL: "UPDATE orc_a SET k = k + 1 WHERE CURRENT OF cur", Kind: Write, Tables: []string{"orc_a"}}}
	}
	return []Step{{SQL: fmt.Sprintf("FETCH %d FROM cur", 1+g.r.Intn(9)), Kind: Read, Ordered: true}}
}

// aid is an id of orc_a: mostly an existing (even) one, sometimes a new one.
func (g *gen) aid() int {
	if g.r.Intn(5) == 0 {
		return 1 + 2*g.r.Intn(g.s.RowsA+50)
	}
	return 2 * (1 + g.r.Intn(g.s.RowsA))
}

func (g *gen) pred() string {
	r := g.r
	switch r.Intn(14) {
	case 0:
		return fmt.Sprintf("k = %d", r.Intn(20))
	case 1:
		lo := r.Intn(2 * g.s.RowsA)
		return fmt.Sprintf("id BETWEEN %d AND %d", lo, lo+r.Intn(120))
	case 2:
		return fmt.Sprintf("s LIKE '%s%%'", []string{"a", "b", "G", "d", "A", "x", "z", "é", "Ü"}[r.Intn(9)])
	case 3:
		return fmt.Sprintf("n > %d", r.Intn(1000))
	case 4:
		return "u IS NULL AND k < " + fmt.Sprint(r.Intn(20))
	case 5:
		return "ci = " + str(r)
	case 6:
		return fmt.Sprintf("e = '%s' AND k > %d", []string{"new", "paid", "void"}[r.Intn(3)], r.Intn(20))
	case 7:
		return fmt.Sprintf("t < '2026-01-%02d'", 1+r.Intn(28))
	case 8:
		return fmt.Sprintf("lower(ci) = lower(%s)", str(r))
	case 9:
		return fmt.Sprintf("k < 5 AND n < %d", r.Intn(1000))
	case 10:
		return fmt.Sprintf("j @> '{\"v\": %d}'", r.Intn(50))
	case 11:
		return fmt.Sprintf("arr && ARRAY[%d] AND id < %d", r.Intn(9), r.Intn(400))
	case 12:
		return fmt.Sprintf("uu = '00000000-0000-0000-0000-%012d'", 1+r.Intn(g.s.RowsA))
	}
	return fmt.Sprintf("id IN (%d, %d, %d)", g.aid(), g.aid(), g.aid())
}

const aCols = "(id, k, s, ci, v, n, t, ts, u, e, j, f, arr, raw, uu, p)"

func (g *gen) aRow(id int) string {
	u := "NULL"
	if g.r.Intn(2) == 0 {
		u = fmt.Sprint(7 * g.r.Intn(g.s.RowsA+40))
	}
	return fmt.Sprintf(`(%d, %d, %s, %s, 'm%d', %d.50, '2026-02-%02d 00:00:00', '2026-04-01 08:00:00+00', %s, '%s', '{"v": %d}', %d.5, '{%d}', '\xff', NULL, %d)`,
		id, g.r.Intn(20), str(g.r), str(g.r), g.r.Intn(5), g.r.Intn(900), 1+g.r.Intn(27), u,
		[]string{"new", "paid", "void"}[g.r.Intn(3)], g.r.Intn(50), g.r.Intn(90), g.r.Intn(9), g.r.Intn(50))
}

// nu is a value of orc_n's unique column: mostly one a Source row has.
func (g *gen) nu() int { return 1 + g.r.Intn(rowsN+15) }

func (g *gen) write() Step {
	r := g.r
	w := func(sql string, tables ...string) Step { return Step{SQL: sql, Kind: Write, Tables: tables} }
	// What a change of orc_a's rows can reach.
	fam := []string{"orc_a", "orc_b", "orc_n", "orc_log"}
	switch r.Intn(44) {
	case 0:
		return w("INSERT INTO orc_a "+aCols+" VALUES "+g.aRow(g.aid()), "orc_a")
	case 1:
		return w(fmt.Sprintf("INSERT INTO orc_a %s VALUES %s, %s, %s", aCols, g.aRow(g.aid()), g.aRow(g.aid()), g.aRow(g.aid())), "orc_a")
	case 2:
		return w(fmt.Sprintf("INSERT INTO orc_a %s VALUES %s, %s ON CONFLICT DO NOTHING RETURNING id, k, s", aCols, g.aRow(g.aid()), g.aRow(g.aid())), "orc_a")
	case 3:
		return w(fmt.Sprintf("INSERT INTO orc_a %s VALUES %s ON CONFLICT (id) DO UPDATE SET k = orc_a.k + 1, s = excluded.s RETURNING *", aCols, g.aRow(g.aid())), "orc_a")
	case 4:
		return w(fmt.Sprintf("INSERT INTO orc_a %s VALUES %s ON CONFLICT (u) DO UPDATE SET n = excluded.n RETURNING id, n", aCols, g.aRow(g.aid())), "orc_a")
	case 5:
		return w(fmt.Sprintf("UPDATE orc_a SET k = k + 1, s = %s WHERE %s", str(r), g.pred()), "orc_a")
	case 6:
		return w(fmt.Sprintf("UPDATE orc_a SET n = n + 1.25, ci = %s, j = j || '{\"z\": 1}', arr = arr || %d WHERE %s RETURNING id, n, ci, j, arr", str(r), r.Intn(9), g.pred()), "orc_a")
	case 7:
		return w(fmt.Sprintf("UPDATE orc_a SET id = id + 1 WHERE id = %d", g.aid()), fam...)
	case 8:
		return w("DELETE FROM orc_a WHERE "+g.pred(), fam...)
	case 9:
		return w(fmt.Sprintf("UPDATE orc_a SET u = %d WHERE id = %d", 7*r.Intn(g.s.RowsA+40), g.aid()), "orc_a")
	case 10:
		return w(fmt.Sprintf("DELETE FROM orc_b WHERE v = %d RETURNING *", r.Intn(50)), "orc_b", "orc_log")
	case 11:
		aid := "NULL"
		if r.Intn(5) != 0 {
			aid = fmt.Sprint(g.aid())
		}
		return w(fmt.Sprintf("INSERT INTO orc_b VALUES (%d, %s, %d, 'n%d')", 100000+r.Intn(400), aid, r.Intn(50), r.Intn(7)), "orc_b")
	case 12:
		return w(fmt.Sprintf("UPDATE orc_b SET a_id = %d, v = v - %d WHERE id = %d", g.aid(), r.Intn(20), 1+r.Intn(g.s.RowsB)), "orc_b")
	case 13:
		return w(fmt.Sprintf("UPDATE orc_b SET v = orc_b.v + 1 FROM orc_a WHERE orc_b.a_id = orc_a.id AND orc_a.k < %d", r.Intn(8)), "orc_b")
	case 14:
		return w(fmt.Sprintf("DELETE FROM orc_b USING orc_a WHERE orc_b.a_id = orc_a.id AND orc_a.k = %d", r.Intn(20)), "orc_b", "orc_log")
	case 15:
		x := r.Intn(6)
		return w(fmt.Sprintf("INSERT INTO orc_c VALUES (%d, 'v%d'), (%d, 'v%d')", x, x, x, x), "orc_c")
	case 16:
		x := r.Intn(6)
		return w(fmt.Sprintf("UPDATE orc_c SET x = x + 10, y = 'w%d' WHERE x = %d", x, x), "orc_c")
	case 17:
		return w(fmt.Sprintf("DELETE FROM orc_c WHERE x = %d", r.Intn(16)), "orc_c")
	case 18:
		gg := []string{"abc", "abd", "ABC", "b", "zz", "new"}[r.Intn(6)]
		return w(fmt.Sprintf("INSERT INTO orc_d VALUES ('%s', %d, 'n%d') ON CONFLICT (g, h) DO UPDATE SET val = orc_d.val || '+' RETURNING *", gg, int64(r.Intn(40))*1000003, r.Intn(9)), "orc_d")
	case 19:
		return w(fmt.Sprintf("UPDATE orc_d SET h = h + 1 WHERE g = '%s' AND h < %d", []string{"abc", "b", "zz"}[r.Intn(3)], int64(r.Intn(20))*1000003), "orc_d")
	case 20:
		return w(fmt.Sprintf("INSERT INTO orc_a %s SELECT id + 100001, k, s, ci, v, n, t, ts, NULL, e, j, f, arr, raw, uu, p FROM orc_a WHERE %s ORDER BY id LIMIT 5", aCols, g.pred()), "orc_a")
	case 21:
		u, aid := "NULL", "NULL"
		if r.Intn(3) != 0 {
			u = fmt.Sprint(g.nu())
		}
		if r.Intn(2) == 0 {
			aid = fmt.Sprint(g.aid())
		}
		return w(fmt.Sprintf("INSERT INTO orc_n VALUES (%s, %d, %s, 'i%d')", u, r.Intn(8), aid, r.Intn(7)), "orc_n")
	case 22:
		return w(fmt.Sprintf("UPDATE orc_n SET u = %d WHERE u = %d", g.nu(), g.nu()), "orc_n")
	case 23:
		return w(fmt.Sprintf("UPDATE orc_n SET m = m + 1, w = 'u%d' WHERE u = %d RETURNING *", r.Intn(7), g.nu()), "orc_n")
	case 24:
		return w(fmt.Sprintf("DELETE FROM orc_n WHERE u IN (%d, %d, %d)", g.nu(), g.nu(), g.nu()), "orc_n")
	case 25:
		m := r.Intn(8)
		return w(fmt.Sprintf("UPDATE orc_n SET w = w || '!' WHERE u IS NULL AND m = %d AND a_id IS NULL", m), "orc_n")
	case 26:
		g.gTag++
		return w(fmt.Sprintf("INSERT INTO orc_g (tag, q) VALUES ('tag%d', %d) RETURNING tag, q", g.gTag-r.Intn(2)*r.Intn(g.gTag), r.Intn(10)), "orc_g")
	case 27:
		return w(fmt.Sprintf("INSERT INTO orc_g (tag, q) VALUES ('tag%d', %d), ('tag%d', %d) ON CONFLICT (tag) DO UPDATE SET q = orc_g.q + excluded.q RETURNING tag, q", 1+r.Intn(g.gTag+9), r.Intn(10), 1000+r.Intn(50), r.Intn(10)), "orc_g")
	case 28:
		return w(fmt.Sprintf("DELETE FROM orc_g WHERE q = %d RETURNING tag", r.Intn(10)), "orc_g")
	case 29:
		return w(fmt.Sprintf("UPDATE orc_p SET k = %d WHERE id = %d RETURNING id, k, v", r.Intn(22), 1+r.Intn(90)), "orc_p")
	case 30:
		return w(fmt.Sprintf("INSERT INTO orc_p VALUES (%d, %d, 'p%d')", 1+r.Intn(120), r.Intn(20), r.Intn(9)), "orc_p")
	case 31:
		return w(fmt.Sprintf("DELETE FROM orc_p WHERE k = %d", r.Intn(20)), "orc_p")
	case 32:
		return w(fmt.Sprintf(`MERGE INTO orc_a AS t USING (VALUES (%d, %d), (%d, %d), (%d, %d)) AS x(id, k) ON t.id = x.id
WHEN MATCHED AND t.k > 15 THEN DELETE
WHEN MATCHED THEN UPDATE SET k = x.k
WHEN NOT MATCHED THEN INSERT (id, k, s) VALUES (x.id, x.k, 'merged') RETURNING merge_action(), t.id, t.k`, g.aid(), r.Intn(20), g.aid(), r.Intn(20), g.aid(), r.Intn(20)), fam...)
	case 33:
		var rows []string
		for i := r.Intn(30) + 1; i > 0; i-- {
			rows = append(rows, fmt.Sprintf("%d\t%d\tcopy%d\n", 100000+r.Intn(2000), r.Intn(20), r.Intn(9)))
		}
		return Step{SQL: "COPY orc_a (id, k, s) FROM STDIN", Copy: strings.Join(rows, ""), Kind: Write, Tables: []string{"orc_a"}}
	case 34:
		return w(fmt.Sprintf("WITH gone AS (DELETE FROM orc_b WHERE a_id = %d RETURNING id, v) INSERT INTO orc_c SELECT v, 'gone' FROM gone", g.aid()), "orc_b", "orc_c", "orc_log")
	case 35:
		return w(fmt.Sprintf("UPDATE orc_av SET s = %s, k = k + %d WHERE id = %d", str(r), r.Intn(4), g.aid()), "orc_a")
	case 36:
		how := []string{"", "", "CONCURRENTLY "}[r.Intn(3)]
		return w("REFRESH MATERIALIZED VIEW "+how+"orc_mv", "orc_mv")
	case 37:
		return w(fmt.Sprintf("UPDATE orc_a SET k = k WHERE id IN (SELECT a_id FROM orc_b WHERE v = %d)", r.Intn(50)), "orc_a")
	case 38:
		return w(fmt.Sprintf("UPDATE orc_a SET p = %d WHERE id = %d", r.Intn(20)-3, g.aid()), "orc_a")
	case 39:
		return Step{SQL: "UPDATE orc_a SET n = n * 2, k = $2 WHERE id = $1 RETURNING id, k, n", Params: []string{fmt.Sprint(g.aid()), fmt.Sprint(r.Intn(20))}, Kind: Write, Tables: []string{"orc_a"}}
	}
	switch r.Intn(8) {
	case 0:
		return w("TRUNCATE orc_c", "orc_c")
	case 1:
		return w("DELETE FROM orc_c", "orc_c")
	case 2:
		if r.Intn(3) == 0 {
			return w("DELETE FROM orc_p", "orc_p")
		}
	case 3:
		if r.Intn(3) == 0 {
			return w("TRUNCATE orc_n", "orc_n")
		}
	case 4:
		if r.Intn(4) == 0 {
			return w("DELETE FROM orc_log", "orc_log")
		}
	}
	return w(fmt.Sprintf("DELETE FROM orc_d WHERE g = '%s' AND h = %d", []string{"abc", "abd", "b"}[r.Intn(3)], int64(r.Intn(30))*1000003), "orc_d")
}

func (g *gen) ddl() []Step {
	if g.o.SourceWrites && g.scols < 2 && g.r.Intn(3) == 0 {
		g.scols++
		return []Step{{SQL: fmt.Sprintf("ALTER TABLE orc_s ADD COLUMN z%d integer NOT NULL DEFAULT %d", g.scols, 3+g.scols), Kind: SourceDDL}}
	}
	if g.inTx {
		return []Step{g.read()}
	}
	switch g.r.Intn(11) {
	case 5:
		return []Step{{SQL: []string{"VACUUM FULL orc_a", "CLUSTER orc_a USING orc_a_k", "VACUUM orc_b", "REINDEX TABLE orc_n"}[g.r.Intn(4)], Kind: DDL, Tables: []string{"orc_a", "orc_b", "orc_n"}}}
	case 6, 9, 10: // rewrites a table that has Source rows
		if g.wide < 3 {
			g.wide++
			alter := []struct{ table, to string }{
				{"orc_g", "q TYPE bigint"}, {"orc_a", "k TYPE bigint"}, {"orc_d", "val TYPE varchar(80)"},
				{"orc_p", "v TYPE varchar(40)"}, {"orc_n", "m TYPE bigint"}, {"orc_b", "w TYPE varchar(20) USING upper(w)"},
			}[g.r.Intn(6)]
			return []Step{{SQL: "ALTER TABLE " + alter.table + " ALTER COLUMN " + alter.to, Kind: DDL, Tables: []string{alter.table}}}
		}
	case 7: // a volatile default rewrites the table too
		if !g.vol {
			g.vol = true
			return []Step{{SQL: "ALTER TABLE orc_d ADD COLUMN r integer DEFAULT (random() * 0)::integer + 7", Kind: DDL, Tables: []string{"orc_d"}}}
		}
	case 8:
		return []Step{
			{SQL: "ALTER TABLE orc_c RENAME TO orc_c2", Kind: DDL},
			{SQL: "SELECT x, y FROM orc_c2", Kind: Read},
			{SQL: "ALTER TABLE orc_c2 RENAME COLUMN y TO z", Kind: DDL},
			{SQL: "UPDATE orc_c2 SET z = z || '.' WHERE x = 1", Kind: Write, Tables: []string{"orc_c2"}},
			{SQL: "ALTER TABLE orc_c2 RENAME COLUMN z TO y", Kind: DDL},
			{SQL: "ALTER TABLE orc_c2 RENAME TO orc_c", Kind: DDL, Tables: []string{"orc_c"}},
		}
	case 0:
		if g.cols < 3 {
			g.cols++
			return []Step{{SQL: fmt.Sprintf("ALTER TABLE orc_a ADD COLUMN extra%d integer DEFAULT %d", g.cols, g.r.Intn(9)), Kind: DDL, Tables: []string{"orc_a"}}}
		}
	case 1:
		if !g.idx {
			g.idx = true
			return []Step{{SQL: "CREATE INDEX orc_a_n ON orc_a (n, id)", Kind: DDL}}
		}
		g.idx = false
		return []Step{{SQL: "DROP INDEX orc_a_n", Kind: DDL}}
	case 2:
		if g.cols > 0 {
			col := g.cols
			g.cols--
			return []Step{{SQL: fmt.Sprintf("ALTER TABLE orc_a DROP COLUMN extra%d", col), Kind: DDL, Tables: []string{"orc_a"}}}
		}
	case 3:
		if !g.temp {
			g.temp = true
			return []Step{{SQL: fmt.Sprintf("CREATE TEMPORARY TABLE tmp AS SELECT id, k FROM orc_a WHERE k = %d", g.r.Intn(20)), Kind: DDL}}
		}
		return []Step{{SQL: "SELECT count(*), sum(tmp.id), count(orc_a.id) FROM tmp LEFT JOIN orc_a USING (id)", Kind: Read}}
	case 4:
		return []Step{{SQL: "ANALYZE orc_a", Kind: DDL}}
	}
	return []Step{g.read()}
}

func (g *gen) sourceWrite() Step {
	w := func(q string) Step { return Step{SQL: q, Kind: SourceWrite} }
	switch g.r.Intn(4) {
	case 0:
		g.sNext++
		return w(fmt.Sprintf("INSERT INTO orc_s (id, q, r) VALUES (%d, %d, 'src%d')", g.sNext, g.r.Intn(15), g.r.Intn(9)))
	case 1:
		return w(fmt.Sprintf("UPDATE orc_s SET q = q + 1, r = 'u%d' WHERE q = %d", g.r.Intn(9), g.r.Intn(15)))
	case 2:
		return w(fmt.Sprintf("DELETE FROM orc_s WHERE id = %d", 1+g.r.Intn(g.sNext)))
	}
	return w(fmt.Sprintf("UPDATE orc_s SET id = id + 1000 WHERE id = %d", 1+g.r.Intn(g.sNext)))
}

// read makes a query. Doubles are aggregated as numeric: a sum of doubles
// depends on the order the rows are added in, which no query fixes.
func (g *gen) read() Step {
	r := g.r
	q := func(sql string, ordered bool) Step { return Step{SQL: sql, Kind: Read, Ordered: ordered} }
	p := func(sql string, ordered bool, params ...any) Step {
		st := q(sql, ordered)
		for _, v := range params {
			st.Params = append(st.Params, fmt.Sprint(v))
		}
		return st
	}
	lock := ""
	if g.inTx && r.Intn(3) == 0 {
		lock = []string{" FOR UPDATE", " FOR SHARE", " FOR NO KEY UPDATE", " FOR KEY SHARE"}[r.Intn(4)]
	}
	switch r.Intn(48) {
	case 0:
		return q(fmt.Sprintf("SELECT * FROM orc_a WHERE %s ORDER BY id%s", g.pred(), lock), true)
	case 1:
		return q(fmt.Sprintf("SELECT id, k FROM orc_a WHERE %s ORDER BY id LIMIT %d OFFSET %d", g.pred(), 1+r.Intn(20), r.Intn(10)), true)
	case 2:
		return q(fmt.Sprintf("SELECT id FROM orc_a ORDER BY id DESC LIMIT %d", 1+r.Intn(40)), true)
	case 3:
		return q(fmt.Sprintf("SELECT k, count(*), sum(n), min(s), max(t), avg(f::numeric) FROM orc_a GROUP BY k HAVING count(*) > %d ORDER BY k", r.Intn(3)), true)
	case 4:
		return q("SELECT count(*) FROM "+[]string{"orc_a", "orc_b", "orc_c", "orc_d", "orc_n", "orc_s", "orc_g", "orc_p", "orc_log"}[r.Intn(9)], false)
	case 5:
		return q("SELECT min(id), max(id), count(u), count(DISTINCT k), min(ci), max(s) FROM orc_a", false)
	case 6:
		return q(fmt.Sprintf("SELECT s, id FROM orc_a WHERE s >= %s ORDER BY s, id LIMIT 15", str(r)), true)
	case 7:
		return q(fmt.Sprintf("SELECT orc_a.id, orc_b.v FROM orc_a JOIN orc_b ON orc_b.a_id = orc_a.id WHERE orc_a.k < %d", r.Intn(20)), false)
	case 8:
		return q(fmt.Sprintf("SELECT orc_a.id, orc_b.id FROM orc_a LEFT JOIN orc_b ON orc_b.a_id = orc_a.id WHERE orc_a.id < %d", r.Intn(200)), false)
	case 9:
		return q(fmt.Sprintf("SELECT orc_a.id, orc_b.a_id FROM orc_a RIGHT JOIN orc_b ON orc_b.a_id = orc_a.id WHERE orc_b.v < %d", r.Intn(20)), false)
	case 10:
		return q(fmt.Sprintf("SELECT x.id, y.id FROM orc_a x JOIN orc_a y ON x.k = y.k AND x.id < y.id WHERE x.id < %d AND y.id < %d", 40+r.Intn(60), 40+r.Intn(60)), false)
	case 11:
		return q(fmt.Sprintf("SELECT id FROM orc_a WHERE id IN (SELECT a_id FROM orc_b WHERE v > %d) ORDER BY id", r.Intn(50)), true)
	case 12:
		return q(fmt.Sprintf("SELECT id FROM orc_a WHERE EXISTS (SELECT 1 FROM orc_b WHERE orc_b.a_id = orc_a.id AND orc_b.v = %d) ORDER BY id", r.Intn(50)), true)
	case 13:
		return q(fmt.Sprintf("SELECT id, (SELECT max(v) FROM orc_b WHERE orc_b.a_id = orc_a.id), orc_count(id) FROM orc_a WHERE %s ORDER BY id", g.pred()), true)
	case 14:
		return q(fmt.Sprintf("SELECT dk, cnt FROM (SELECT k AS dk, count(*) AS cnt FROM orc_a GROUP BY k) t WHERE cnt > %d ORDER BY dk", r.Intn(30)), true)
	case 15:
		return q(fmt.Sprintf("SELECT id FROM orc_a WHERE k = %d %s SELECT a_id FROM orc_b WHERE v < %d ORDER BY 1", r.Intn(20), []string{"UNION", "INTERSECT", "EXCEPT"}[r.Intn(3)], r.Intn(50)), true)
	case 16:
		return q(fmt.Sprintf("SELECT x, y FROM orc_c UNION ALL SELECT k, s FROM orc_a WHERE id < %d", r.Intn(60)), false)
	case 17:
		return q(fmt.Sprintf("WITH t AS MATERIALIZED (SELECT id, k FROM orc_a WHERE %s) SELECT k, count(*) FROM t GROUP BY k ORDER BY k", g.pred()), true)
	case 18:
		return q(fmt.Sprintf("SELECT id, k, row_number() OVER w, sum(n) OVER w, lag(id) OVER w FROM orc_a WHERE %s WINDOW w AS (PARTITION BY k ORDER BY id) ORDER BY id", g.pred()), true)
	case 19:
		return q(fmt.Sprintf("SELECT * FROM orc_a WHERE u = %d%s", 7*r.Intn(g.s.RowsA), lock), false)
	case 20:
		return q(fmt.Sprintf("SELECT * FROM orc_a WHERE id = %d%s", g.aid(), lock), false)
	case 21:
		return q("SELECT lower(ci) AS lc, count(*) FROM orc_a GROUP BY lc ORDER BY lc", true)
	case 22:
		return q(fmt.Sprintf("SELECT id FROM orc_a WHERE ci = %s ORDER BY id", str(r)), true)
	case 23:
		return q("SELECT x, y, count(*) FROM orc_c GROUP BY x, y ORDER BY x, y", true)
	case 24:
		return q(fmt.Sprintf("SELECT * FROM orc_d WHERE g = '%s' AND h BETWEEN %d AND %d ORDER BY g, h%s", []string{"abc", "ABC", "b", "zz"}[r.Intn(4)], int64(r.Intn(10))*1000003, int64(10+r.Intn(20))*1000003, lock), true)
	case 25:
		return q("SELECT g, count(*), max(h), string_agg(val, ',' ORDER BY h) FROM orc_d GROUP BY g ORDER BY g", true)
	case 26:
		return q(fmt.Sprintf("SELECT id, j -> 'v', j ->> 'w', jsonb_array_length(j -> 'a'), ts, arr, raw, uu, t - interval '1 day 2 hours' FROM orc_a WHERE %s ORDER BY id", g.pred()), true)
	case 27:
		return q("SELECT DISTINCT e, k FROM orc_a ORDER BY e, k", true)
	case 28:
		return q(fmt.Sprintf("SELECT id, q, r FROM orc_s WHERE q = %d ORDER BY id%s", r.Intn(15), lock), true)
	case 29:
		return q(fmt.Sprintf("SELECT * FROM orc_n WHERE u = %d%s", g.nu(), lock), false)
	case 30:
		return q(fmt.Sprintf("SELECT u, m, w FROM orc_n WHERE u IN (%d, %d, %d, %d)", g.nu(), g.nu(), g.nu(), g.nu()), false)
	case 31:
		return q(fmt.Sprintf("SELECT * FROM orc_n WHERE m = %d%s", r.Intn(9), lock), false)
	case 32:
		return q("SELECT m, w FROM orc_n WHERE u IS NULL", false)
	case 33:
		return q(fmt.Sprintf("SELECT orc_a.id, orc_n.u, orc_n.m FROM orc_a JOIN orc_n ON orc_n.a_id = orc_a.id WHERE orc_a.k < %d", r.Intn(20)), false)
	case 34:
		return q(fmt.Sprintf("SELECT a.id, b.id FROM (SELECT id FROM orc_a WHERE k = %d) a FULL JOIN (SELECT id, a_id FROM orc_b WHERE v < 10) b ON b.a_id = a.id", r.Intn(20)), false)
	case 35:
		return q(fmt.Sprintf("SELECT a.id, l.v FROM orc_a a CROSS JOIN LATERAL (SELECT v FROM orc_b b WHERE b.a_id = a.id ORDER BY v DESC, b.id LIMIT 2) l WHERE a.k = %d ORDER BY a.id, l.v", r.Intn(20)), true)
	case 36:
		return q(fmt.Sprintf("SELECT DISTINCT ON (k) k, id, s FROM orc_a WHERE id < %d ORDER BY k, id DESC", r.Intn(500)), true)
	case 37:
		return q("WITH RECURSIVE t(id) AS (SELECT min(id) FROM orc_a UNION ALL SELECT (SELECT min(a.id) FROM orc_a a WHERE a.id > t.id) FROM t WHERE t.id < 60) SELECT id FROM t ORDER BY id", true)
	case 38:
		return q(fmt.Sprintf("SELECT * FROM orc_av WHERE id < %d ORDER BY id", r.Intn(200)), true)
	case 39:
		return q("SELECT * FROM orc_mv ORDER BY k", true)
	case 40:
		return q(fmt.Sprintf("SELECT tag, q FROM orc_g WHERE tag = 'tag%d'%s", 1+r.Intn(g.gTag+5), lock), false)
	case 41:
		return q(fmt.Sprintf("SELECT * FROM orc_p WHERE k = %d ORDER BY id, k%s", r.Intn(20), lock), true)
	case 42:
		return q(fmt.Sprintf("SELECT id, k, v FROM orc_p WHERE id BETWEEN %d AND %d ORDER BY id, k", r.Intn(60), 60+r.Intn(60)), true)
	case 43:
		return q(fmt.Sprintf("SELECT b_id, v FROM orc_log WHERE v < %d", r.Intn(50)), false)
	case 44:
		return p("SELECT id, k, s FROM orc_a WHERE id = $1", false, g.aid())
	case 45:
		return p("SELECT id FROM orc_a WHERE k = $1 AND id > $2 ORDER BY id LIMIT $3", true, r.Intn(20), r.Intn(200), 1+r.Intn(10))
	case 46:
		return p("SELECT count(*), sum(orc_b.v) FROM orc_a JOIN orc_b ON orc_b.a_id = orc_a.id WHERE orc_a.id = ANY($1::int[])", false,
			fmt.Sprintf("{%d,%d,%d,%d}", g.aid(), g.aid(), g.aid(), g.aid()))
	}
	return q(fmt.Sprintf("SELECT orc_a.id, orc_s.r FROM orc_a JOIN orc_s ON orc_s.q = orc_a.k WHERE orc_a.id < %d ORDER BY orc_a.id, orc_s.id", r.Intn(80)), true)
}
