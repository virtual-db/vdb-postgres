// concurrency.go: three sessions at READ COMMITTED, REPEATABLE READ and
// SERIALIZABLE run short transactions, interleaved statement by statement in a
// seed-chosen order, on VDB and in the same order on the reference. It checks
// what each session sees of the others' writes, savepoints and rollbacks.
//
// The sessions never wait for each other by construction, so the comparison
// does not depend on timing: session k writes only rows of orc_a whose id is k
// modulo 3, by primary key, with unique values no other session uses, and locks
// only its own rows.
package oracle

import (
	"fmt"
	"math/rand"
	"sort"
)

var isolations = []string{"READ COMMITTED", "REPEATABLE READ", "SERIALIZABLE"}

type conState struct {
	k      int
	iso    string
	inTx   bool
	failed bool         // the transaction is aborted
	exists map[int]bool // the session's view of its own rows
	undo   []func()
}

func (st *conState) revert() {
	for i := len(st.undo) - 1; i >= 0; i-- {
		st.undo[i]()
	}
	st.undo = nil
}

// generateConcurrent makes the interleaved steps of three sessions.
func generateConcurrent(s *Schema, seed int64, steps int) []Step {
	r := rand.New(rand.NewSource(seed*104729 + 3))
	var states []*conState
	var out []Step
	for k := 0; k < 3; k++ {
		st := &conState{k: k, iso: isolations[(uint64(k)+uint64(seed))%uint64(len(isolations))], exists: map[int]bool{}}
		for i := 1; i <= s.RowsA; i++ {
			if (2*i)%3 == k {
				st.exists[2*i] = true
			}
		}
		states = append(states, st)
		out = append(out, Step{SQL: "SET SESSION CHARACTERISTICS AS TRANSACTION ISOLATION LEVEL " + st.iso, Kind: Tx, Session: k})
	}
	for len(out) < steps {
		k := r.Intn(3)
		st := concurrentStep(r, s, states[k])
		st.Session = k
		out = append(out, st)
	}
	for k, st := range states {
		if st.inTx {
			out = append(out, Step{SQL: "COMMIT", Kind: Tx, Session: k})
		}
	}
	return out
}

func ownRow(r *rand.Rand, st *conState) (int, bool) {
	if len(st.exists) == 0 {
		return 0, false
	}
	ids := make([]int, 0, len(st.exists))
	for id := range st.exists {
		ids = append(ids, id)
	}
	sort.Ints(ids)
	return ids[r.Intn(len(ids))], true
}

func concurrentStep(r *rand.Rand, s *Schema, st *conState) Step {
	x := r.Intn(100)
	switch {
	case !st.inTx && x < 25:
		st.inTx, st.failed, st.undo = true, false, nil
		return Step{SQL: "BEGIN", Kind: Tx}
	case st.inTx && x < 15:
		st.inTx = false
		if st.failed || r.Intn(3) == 0 {
			st.revert()
			return Step{SQL: "ROLLBACK", Kind: Tx}
		}
		st.undo = nil
		return Step{SQL: "COMMIT", Kind: Tx}
	case x < 50:
		return concurrentWrite(r, s, st)
	}
	switch r.Intn(6) {
	case 0:
		return Step{SQL: "SELECT count(*), sum(k) FROM orc_a", Kind: Read}
	case 1:
		lo := r.Intn(2 * s.RowsA)
		return Step{SQL: fmt.Sprintf("SELECT id, k, s FROM orc_a WHERE id BETWEEN %d AND %d ORDER BY id", lo, lo+60), Kind: Read, Ordered: true}
	case 2:
		return Step{SQL: "SELECT k, count(*) FROM orc_a GROUP BY k ORDER BY k", Kind: Read, Ordered: true}
	case 3:
		if id, ok := ownRow(r, st); ok && st.inTx {
			return Step{SQL: fmt.Sprintf("SELECT id, k FROM orc_a WHERE id = %d FOR UPDATE", id), Kind: Read}
		}
	case 4:
		return Step{SQL: fmt.Sprintf("SELECT orc_a.id, orc_b.v FROM orc_a JOIN orc_b ON orc_b.a_id = orc_a.id WHERE orc_a.k = %d", r.Intn(20)), Kind: Read}
	}
	return Step{SQL: fmt.Sprintf("SELECT id, k, s FROM orc_a WHERE id %% 3 = %d ORDER BY id LIMIT 30", r.Intn(3)), Kind: Read, Ordered: true}
}

func concurrentWrite(r *rand.Rand, s *Schema, st *conState) Step {
	w := func(sql string) Step { return Step{SQL: sql, Kind: Write, Tables: []string{"orc_a"}} }
	change := func(undo func()) {
		if st.inTx {
			st.undo = append(st.undo, undo)
		}
	}
	switch r.Intn(3) {
	case 0:
		if id, ok := ownRow(r, st); ok {
			return w(fmt.Sprintf("UPDATE orc_a SET k = k + 1, s = 'c%d', n = n + 1 WHERE id = %d", st.k, id))
		}
	case 1:
		if id, ok := ownRow(r, st); ok && (s.OnDelete == "CASCADE" || s.OnDelete == "SET NULL") {
			delete(st.exists, id)
			change(func() { st.exists[id] = true })
			return w(fmt.Sprintf("DELETE FROM orc_a WHERE id = %d", id))
		}
	}
	id := 3*(500000+r.Intn(100000)) + st.k
	for st.exists[id] {
		id += 3
	}
	st.exists[id] = true
	change(func() { delete(st.exists, id) })
	return w(fmt.Sprintf("INSERT INTO orc_a (id, k, s, n, u) VALUES (%d, %d, 'c%d', 1.00, %d)", id, r.Intn(20), st.k, 1000000+3*id+st.k))
}
