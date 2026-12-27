// Test 3: random transactions from many clients at once, then checks that hold
// only if no change was lost, doubled or half done. Runs the same on VDB and
// on plain PostgreSQL. A client counts an effect only once its COMMIT returned.
// usage: stress -dsn DSN -seed N -time 8s -clients 10
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"math/rand"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const accounts, keys, parents, jobs = 40, 30, 25, 3000
const slots, slotRows = 12, 60 // tables that are emptied as a whole, and what each starts with

type client struct {
	c     *pgx.Conn
	r     *rand.Rand
	hits  map[int]int
	acct  int
	child int
	jobs  int
	slots [slots + 1]int
	did   map[string]int
	errs  map[string]int
	bad   []string
}

var ctx = context.Background()

func (c *client) exec(tx pgx.Tx, q string, a ...any) error {
	_, err := tx.Exec(ctx, q, a...)
	return err
}

type op struct {
	name string
	iso  string // "" picks one of the three levels
	run  func(c *client, tx pgx.Tx, iso string) (func(), error)
}

var rolledBack = errors.New("rolled back on purpose")

func two(c *client) (int, int) {
	a := 1 + c.r.Intn(accounts)
	b := 1 + c.r.Intn(accounts-1)
	if b >= a {
		b++
	}
	return a, b
}

func transfer(c *client, tx pgx.Tx, iso string) (func(), error) {
	a, b := two(c)
	x := 1 + c.r.Intn(50)
	how := c.r.Intn(3)
	for i, id := range []int{a, b} {
		d := x
		if i == 0 {
			d = -x
		}
		var err error
		if how == 0 || how == 2 && iso == "read committed" {
			err = c.exec(tx, "UPDATE acct SET bal = bal + $1, n = n + 1 WHERE id = $2", d, id)
		} else {
			q, bal := "SELECT bal FROM acct WHERE id = $1", 0
			if how == 1 {
				q += " FOR UPDATE"
			}
			if err = tx.QueryRow(ctx, q, id).Scan(&bal); err == nil {
				err = c.exec(tx, "UPDATE acct SET bal = $1, n = n + 1 WHERE id = $2", bal+d, id)
			}
		}
		if err != nil {
			return nil, err
		}
	}
	return func() { c.acct += 2 }, nil
}

var ops = []op{
	{"transfer", "", transfer},
	{"transfer", "", transfer},
	{"transfer rolled back", "", func(c *client, tx pgx.Tx, iso string) (func(), error) {
		if _, err := transfer(c, tx, iso); err != nil {
			return nil, err
		}
		return nil, rolledBack
	}},
	{"savepoint", "", func(c *client, tx pgx.Tx, iso string) (func(), error) {
		a, b := two(c)
		if err := c.exec(tx, "UPDATE acct SET bal = bal - 1, n = n + 1 WHERE id = $1", a); err != nil {
			return nil, err
		}
		sp, err := tx.Begin(ctx)
		if err != nil {
			return nil, err
		}
		if err := c.exec(sp, "UPDATE acct SET bal = bal + 500, n = n + 9 WHERE id IN ($1, $2)", a, b); err != nil {
			return nil, err
		}
		if err := c.exec(sp, "DELETE FROM hits WHERE k = $1", 1+c.r.Intn(keys)); err != nil {
			return nil, err
		}
		if err := sp.Rollback(ctx); err != nil {
			return nil, err
		}
		if err := c.exec(tx, "UPDATE acct SET bal = bal + 1, n = n + 1 WHERE id = $1", b); err != nil {
			return nil, err
		}
		return func() { c.acct += 2 }, nil
	}},
	{"insert or count", "", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		k := 1 + c.r.Intn(keys)
		err := c.exec(tx, "INSERT INTO hits VALUES ($1, 1) ON CONFLICT (k) DO UPDATE SET n = hits.n + 1", k)
		return func() { c.hits[k]++ }, err
	}},
	{"insert or count", "", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		k := 1 + c.r.Intn(keys)
		err := c.exec(tx, "INSERT INTO hits VALUES ($1, 1) ON CONFLICT (k) DO UPDATE SET n = hits.n + 1", k)
		return func() { c.hits[k]++ }, err
	}},
	{"delete count", "", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		k, n := 1+c.r.Intn(keys), 0
		err := tx.QueryRow(ctx, "DELETE FROM hits WHERE k = $1 RETURNING n", k).Scan(&n)
		if err == pgx.ErrNoRows {
			err = nil
		}
		return func() { c.hits[k] -= n }, err
	}},
	{"count a range", "", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		k := 1 + c.r.Intn(keys)
		rows, err := tx.Query(ctx, "UPDATE hits SET n = n + 1 WHERE k BETWEEN $1 AND $2 RETURNING k", k, k+3)
		if err != nil {
			return nil, err
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[int])
		return func() {
			for _, k := range got {
				c.hits[k]++
			}
		}, err
	}},
	{"add child", "", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		p := 1 + c.r.Intn(parents)
		if err := c.exec(tx, "INSERT INTO pet VALUES ($1)", p); err != nil {
			return nil, err
		}
		err := c.exec(tx, "INSERT INTO child (parent) VALUES ($1)", p)
		return func() { c.child++ }, err
	}},
	{"delete child", "", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		t, err := tx.Exec(ctx, "DELETE FROM child WHERE id = (SELECT min(id) FROM child WHERE parent = $1)", 1+c.r.Intn(parents))
		return func() { c.child -= int(t.RowsAffected()) }, err
	}},
	{"delete parent", "", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		return func() {}, c.exec(tx, "DELETE FROM parent WHERE id = $1", 1+c.r.Intn(parents))
	}},
	{"add parent", "", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		return func() {}, c.exec(tx, "INSERT INTO parent VALUES ($1, 'new')", 1+c.r.Intn(parents))
	}},
	{"add parents", "", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		return func() {}, c.exec(tx, "INSERT INTO parent SELECT i, 'new' FROM generate_series($1::int, $1 + $2) i", 1+c.r.Intn(parents), c.r.Intn(4))
	}},
	{"delete parents", "", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		a := 1 + c.r.Intn(parents)
		return func() {}, c.exec(tx, "DELETE FROM parent WHERE id BETWEEN $1 AND $2", a, a+c.r.Intn(3))
	}},
	{"replace parents", "", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		if err := c.exec(tx, "DELETE FROM parent p WHERE id > $1 AND NOT EXISTS (SELECT FROM child WHERE parent = p.id) AND NOT EXISTS (SELECT FROM pet WHERE parent = p.id)", c.r.Intn(parents)); err != nil {
			return nil, err
		}
		return func() {}, c.exec(tx, "INSERT INTO parent SELECT i, 'again' FROM generate_series(1, $1::int) i WHERE NOT EXISTS (SELECT FROM parent WHERE id = i)", parents)
	}},
	{"edit parents", "", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		a := 1 + c.r.Intn(parents)
		return func() {}, c.exec(tx, "UPDATE parent SET note = note || '+' WHERE id BETWEEN $1 AND $2", a, a+3)
	}},
	{"renumber parent", "", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		return func() {}, c.exec(tx, "UPDATE parent SET id = $1 WHERE id = $2", 1+c.r.Intn(parents), 1+c.r.Intn(parents))
	}},
	{"edit parent", "", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		return func() {}, c.exec(tx, "UPDATE parent SET note = note || '.' WHERE id = $1", 1+c.r.Intn(parents))
	}},
	{"rename", "", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		return func() {}, c.exec(tx, "UPDATE usr SET name = $1 WHERE id = $2", fmt.Sprint("u", c.r.Intn(60)), 1+c.r.Intn(accounts))
	}},
	{"take a job", "read committed", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		id := 0
		err := tx.QueryRow(ctx, "SELECT id FROM job WHERE NOT done ORDER BY id LIMIT 1 FOR UPDATE SKIP LOCKED").Scan(&id)
		if err == pgx.ErrNoRows {
			return func() {}, nil
		}
		if err == nil {
			err = c.exec(tx, "UPDATE job SET done = true, runs = runs + 1 WHERE id = $1", id)
		}
		return func() { c.jobs++ }, err
	}},
	{"on call", "serializable", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		s, on := 1+c.r.Intn(6), 0
		if err := tx.QueryRow(ctx, "SELECT count(*) FROM doc WHERE shift = $1 AND working", s).Scan(&on); err != nil {
			return nil, err
		}
		if on < 1 {
			c.bad = append(c.bad, fmt.Sprintf("shift %d had nobody on call", s))
		}
		if on >= 2 {
			return func() {}, c.exec(tx, "UPDATE doc SET working = false WHERE shift = $1 AND who = $2", s, 1+c.r.Intn(3))
		}
		return func() {}, c.exec(tx, "UPDATE doc SET working = true WHERE shift = $1", s)
	}},
	{"stopped by a timeout", "", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		if err := c.exec(tx, fmt.Sprintf("SET LOCAL statement_timeout = %d", 1+c.r.Intn(12))); err != nil {
			return nil, err
		}
		if err := c.exec(tx, "UPDATE acct SET bal = bal + 1000, n = n + 1"); err != nil {
			return nil, err
		}
		return nil, rolledBack
	}},
	{"read twice", "repeatable read", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		seen := map[string]string{}
		for i := 0; i < 2; i++ {
			if err := c.exec(tx, "SET LOCAL enable_seqscan = "+[]string{"on", "off"}[i]); err != nil {
				return nil, err
			}
			for _, q := range []string{"SELECT sum(bal)::text FROM (SELECT * FROM acct ORDER BY id) x",
				"SELECT coalesce(string_agg(k || ':' || n, ' '), '') FROM (SELECT * FROM hits ORDER BY k) x",
				"SELECT coalesce(string_agg(id || ':' || name, ' '), '') FROM (SELECT * FROM usr ORDER BY id) x",
				"SELECT count(*)::text FROM child LEFT JOIN parent p ON p.id = parent WHERE p.id IS NULL"} {
				v := ""
				if err := tx.QueryRow(ctx, q).Scan(&v); err != nil {
					return nil, err
				}
				if old, ok := seen[q]; ok && old != v {
					c.bad = append(c.bad, "one snapshot gave two answers: "+q+"\n    "+old+"\n    "+v)
				}
				seen[q] = v
				if strings.Contains(q, "sum(bal)") && v != fmt.Sprint(accounts*1000) {
					c.bad = append(c.bad, "a snapshot saw half a transfer: total "+v)
				}
				if strings.Contains(q, "LEFT JOIN") && v != "0" {
					c.bad = append(c.bad, "a snapshot saw "+v+" children without a parent")
				}
			}
		}
		return func() {}, nil
	}},
	{"empty a table", "", func(c *client, tx pgx.Tx, iso string) (func(), error) {
		s := 1 + c.r.Intn(slots)
		t := fmt.Sprint("slot_", s)
		n := 0
		add := func(q string, a ...any) error {
			r, err := tx.Exec(ctx, q, a...)
			if r.Insert() {
				n += int(r.RowsAffected())
			} else if r.Delete() {
				n -= int(r.RowsAffected())
			}
			return err
		}
		before := n
		if c.r.Intn(3) == 0 { // rows of its own first
			if err := add("INSERT INTO "+t+" SELECT g FROM generate_series($1::int, $1 + 5) g ON CONFLICT DO NOTHING", 1+c.r.Intn(90)); err != nil {
				return nil, err
			}
		}
		if c.r.Intn(3) == 0 {
			sp, err := tx.Begin(ctx)
			if err != nil {
				return nil, err
			}
			if err := c.exec(sp, "DELETE FROM "+t); err != nil {
				return nil, err
			}
			if err := sp.Rollback(ctx); err != nil {
				return nil, err
			}
		}
		if err := add("DELETE FROM " + t); err != nil {
			return nil, err
		}
		if iso != "read committed" {
			left := ""
			if err := tx.QueryRow(ctx, "SELECT (SELECT count(*) FROM "+t+") || ' ' || (SELECT count(id + 0) FROM "+t+")").Scan(&left); err != nil {
				return nil, err
			}
			if left != "0 0" {
				c.bad = append(c.bad, "rows left after deleting all: "+left)
			}
		}
		if c.r.Intn(2) == 0 {
			return nil, rolledBack
		}
		if err := add("INSERT INTO "+t+" SELECT g FROM generate_series($1::int, $1 + $2) g ON CONFLICT DO NOTHING", 1+c.r.Intn(60), c.r.Intn(30)); err != nil {
			return nil, err
		}
		return func() { c.slots[s] += n - before }, nil
	}},
	{"change some rows of it", "", func(c *client, tx pgx.Tx, iso string) (func(), error) {
		s := 1 + c.r.Intn(slots)
		t, a, n := fmt.Sprint("slot_", s), 1+c.r.Intn(60), 0
		var err error
		switch c.r.Intn(5) {
		case 0:
			err = c.exec(tx, "UPDATE "+t+" SET v = v + 1 WHERE id BETWEEN $1 AND $2", a, a+c.r.Intn(8))
		case 1:
			err = c.exec(tx, "SELECT FROM "+t+" WHERE id = $1 FOR UPDATE", a)
		case 2:
			var r pgconn.CommandTag
			r, err = tx.Exec(ctx, "DELETE FROM "+t+" WHERE id BETWEEN $1 AND $2", a, a+c.r.Intn(4))
			n = -int(r.RowsAffected())
		case 3:
			var r pgconn.CommandTag
			r, err = tx.Exec(ctx, "INSERT INTO "+t+" VALUES ($1), ($2) ON CONFLICT DO NOTHING", a, a+40)
			n = int(r.RowsAffected())
		case 4:
			err = c.exec(tx, "UPDATE "+t+" SET id = -id WHERE id = $1", a)
		}
		return func() { c.slots[s] += n }, err
	}},
	// What the Source filters, counts or looks up in bulk, against the same read
	// written so that all rows come to VDB.
	{"read by condition", "", func(c *client, tx pgx.Tx, _ string) (func(), error) {
		n := c.r.Intn(accounts)
		for _, q := range []string{
			"SELECT (SELECT count(*) FROM job) || ' ' || (SELECT count(id + 0) FROM job)",
			"SELECT (SELECT count(*) FROM hits) || ' ' || (SELECT count(k + 0) FROM hits)",
			"SELECT (SELECT count(*) FROM child) || ' ' || (SELECT count(id + 0) FROM child)",
			"SELECT (SELECT count(*) || '/' || coalesce(sum(id), 0) FROM job WHERE done) || ' ' || (SELECT count(*) || '/' || coalesce(sum(id), 0) FROM job WHERE done::int = 1)",
			fmt.Sprintf("SELECT (SELECT count(*) || '/' || coalesce(sum(bal), 0) FROM acct WHERE bal >= 1000 AND n > 0 OR id = %[1]d) || ' ' || (SELECT count(*) || '/' || coalesce(sum(bal), 0) FROM acct WHERE bal + 0 >= 1000 AND n + 0 > 0 OR id + 0 = %[1]d)", n),
			fmt.Sprintf("SELECT (SELECT count(*) || '/' || coalesce(sum(id), 0) FROM usr WHERE name LIKE 'u%[1]d%%' OR name IS NULL) || ' ' || (SELECT count(*) || '/' || coalesce(sum(id), 0) FROM usr WHERE name || '' LIKE 'u%[1]d%%' OR name || '' IS NULL)", n%10),
			"SELECT (SELECT count(*) FROM pet JOIN parent p ON p.id = pet.parent JOIN child c ON c.parent = p.id) || ' ' || (SELECT count(*) FROM pet JOIN parent p ON p.id + 0 = pet.parent + 0 JOIN child c ON c.parent + 0 = p.id + 0)",
		} {
			for _, hash := range []string{"on", "off"} {
				if err := c.exec(tx, "SELECT set_config(s, $1, true) FROM unnest(ARRAY['enable_hashjoin', 'enable_mergejoin']) s", hash); err != nil {
					return nil, err
				}
				v := ""
				if err := tx.QueryRow(ctx, q).Scan(&v); err != nil {
					return nil, err
				}
				if a, b, _ := strings.Cut(v, " "); a != b {
					c.bad = append(c.bad, "two ways to read the same gave two answers: "+q+"\n    "+v)
				}
			}
		}
		return func() {}, nil
	}},
}

func (c *client) once() {
	o := ops[c.r.Intn(len(ops))]
	iso := o.iso
	if iso == "" {
		iso = []string{"read committed", "read committed", "repeatable read", "serializable"}[c.r.Intn(4)]
	}
	tx, err := c.c.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.TxIsoLevel(iso)})
	var done func()
	if err == nil {
		if done, err = o.run(c, tx, iso); err == nil {
			err = tx.Commit(ctx)
		} else {
			_ = tx.Rollback(ctx)
		}
	}
	var pg *pgconn.PgError
	switch {
	case err == nil:
		done()
		c.did[o.name]++
	case errors.Is(err, rolledBack):
		c.did[o.name]++
	case errors.As(err, &pg):
		c.errs[pg.Code]++
		switch pg.Code {
		case "40001", "40P01", "23505", "23503", "57014":
		default:
			c.bad = append(c.bad, "unexpected error in "+o.name+": "+pg.Code+" "+pg.Message)
		}
	default:
		c.bad = append(c.bad, "unexpected error in "+o.name+": "+err.Error())
	}
}

func main() {
	dsn := flag.String("dsn", "", "")
	seed := flag.Int64("seed", 1, "")
	dur := flag.Duration("time", 8*time.Second, "")
	n := flag.Int("clients", 10, "")
	flag.Parse()
	stop := time.Now().Add(*dur)
	cs := make([]*client, *n)
	var wg sync.WaitGroup
	for i := range cs {
		conn, err := pgx.Connect(ctx, *dsn)
		if err != nil {
			panic(err)
		}
		if err := conn.Ping(ctx); err != nil {
			panic(err)
		}
		cs[i] = &client{c: conn, r: rand.New(rand.NewSource(*seed*1000 + int64(i))), hits: map[int]int{}, did: map[string]int{}, errs: map[string]int{}}
	}
	for _, c := range cs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for time.Now().Before(stop) && !c.c.IsClosed() {
				c.once()
			}
		}()
	}
	wg.Wait()
	all := &client{c: cs[0].c, hits: map[int]int{}, did: map[string]int{}, errs: map[string]int{}}
	for _, c := range cs {
		all.acct, all.child, all.jobs = all.acct+c.acct, all.child+c.child, all.jobs+c.jobs
		all.bad = append(all.bad, c.bad...)
		for s, n := range c.slots {
			all.slots[s] += n
		}
		for k, v := range c.hits {
			all.hits[k] += v
		}
		for k, v := range c.did {
			all.did[k] += v
		}
		for k, v := range c.errs {
			all.errs[k] += v
		}
	}
	c, err := pgx.Connect(ctx, *dsn)
	if err != nil {
		panic(err)
	}
	checks := 0
	is := func(what, q string, want any) {
		var got string
		if err := c.QueryRow(ctx, q).Scan(&got); err != nil {
			got = err.Error()
		}
		checks++
		if got != fmt.Sprint(want) {
			all.bad = append(all.bad, fmt.Sprintf("%s: %s, should be %v", what, got, want))
		}
	}
	for _, scan := range []string{"on", "off"} {
		if _, err := c.Exec(ctx, "SET enable_seqscan = "+scan); err != nil {
			panic(err)
		}
		is("total balance", "SELECT sum(bal)::text FROM acct", accounts*1000)
		is("account changes", "SELECT sum(n)::text FROM acct", all.acct)
		var want []string
		for k := 1; k <= keys+3; k++ {
			v := all.hits[k]
			if k <= keys/2 {
				v += 10
			}
			if v != 0 {
				want = append(want, fmt.Sprintf("%d:%d", k, v))
			}
		}
		is("counters", "SELECT string_agg(k || ':' || n, ' ' ORDER BY k) FROM hits", strings.Join(want, " "))
		is("children", "SELECT count(*)::text FROM child", 50+all.child)
		is("children without a parent", "SELECT count(*)::text FROM child LEFT JOIN parent p ON p.id = parent WHERE p.id IS NULL", 0)
		is("pets without a parent", "SELECT count(*)::text FROM pet LEFT JOIN parent p ON p.id = parent WHERE p.id IS NULL", 0)
		is("duplicate names", "SELECT count(*)::text FROM (SELECT name FROM usr GROUP BY name HAVING count(*) > 1) x", 0)
		is("duplicate parents", "SELECT count(*)::text FROM (SELECT id FROM parent GROUP BY id HAVING count(*) > 1) x", 0)
		for s := 1; s <= slots; s++ {
			is(fmt.Sprint("rows of slot_", s), fmt.Sprintf("SELECT count(*) || '/' || count(DISTINCT id) || '/' || count(id + 0) FROM slot_%d", s), fmt.Sprintf("%[1]d/%[1]d/%[1]d", slotRows+all.slots[s]))
		}
		is("users", "SELECT count(*)::text FROM usr", accounts)
		is("jobs done", "SELECT count(*)::text FROM job WHERE done", all.jobs)
		is("jobs run twice", "SELECT count(*)::text FROM job WHERE runs > 1 OR runs = 1 AND NOT done", 0)
		is("shifts with nobody", "SELECT count(*)::text FROM (SELECT shift FROM doc GROUP BY shift HAVING NOT bool_or(working)) x", 0)
	}
	show := func(m map[string]int) string {
		var ks []string
		t := 0
		for k, v := range m {
			ks = append(ks, fmt.Sprintf("%s=%d", k, v))
			t += v
		}
		sort.Strings(ks)
		return fmt.Sprintf("%d (%s)", t, strings.Join(ks, ", "))
	}
	fmt.Printf("seed %d: transactions done %s; errors %s; %d checks, %d wrong\n", *seed, show(all.did), show(all.errs), checks, len(all.bad))
	for i, b := range all.bad {
		if i == 12 {
			fmt.Println("  ...")
			break
		}
		fmt.Println("  WRONG " + b)
	}
	if len(all.bad) > 0 {
		os.Exit(1)
	}
}
