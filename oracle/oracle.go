// oracle.go: the oracle. For each seed the same tables are created and filled
// on the Source and on the reference, a plain PostgreSQL 18 holding a full copy
// of the data; VDB copies the Source. The same generated steps then run on VDB
// and on the reference, and every outcome is compared (exec.go). At the end of a
// case the committed contents of every table are compared, and the Source's
// tables must be as they were filled. A mismatch is shrunk by delta debugging
// to a minimal case, written as a regression file that Replay runs again.
//
// Modes: single (one session, with transactions and savepoints), source (the
// Source writes between steps, and changes a table's definition, which VDB does
// not take over until it restarts) and concurrency (three sessions).
//
// VDB for Postgres copies the Source's schema when it starts, so every case
// calls Env.WaitTables, which restarts VDB: each starts with an empty Delta.
package oracle

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// Mismatch is one difference between VDB and the reference.
type Mismatch struct {
	Seed      int64
	Mode      string
	Step      int
	SQL       string
	What      string
	VDB       Result
	Ref       Result
	Minimal   []Step
	Signature string
	File      string
}

// Report summarises a run.
type Report struct {
	Seeds, Steps int
	Mismatches   []Mismatch
}

func (r *Report) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "oracle: %d cases, %d statements, %d mismatches\n", r.Seeds, r.Steps, len(r.Mismatches))
	sigs := map[string]int{}
	for _, m := range r.Mismatches {
		sigs[m.Signature]++
	}
	keys := make([]string, 0, len(sigs))
	for k := range sigs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Fprintf(&b, "  %3d  %s\n", sigs[k], k)
	}
	for _, m := range r.Mismatches {
		fmt.Fprintf(&b, "\nseed %d (%s) step %d, %s differ: %s\n  vdb:       %s\n  reference: %s\n", m.Seed, m.Mode, m.Step, m.What, m.SQL, m.VDB.short(), m.Ref.short())
		for i, n := 0, 0; i < max(len(m.VDB.Rows), len(m.Ref.Rows)) && n < 3; i++ {
			x, y := at(m.VDB.Rows, i), at(m.Ref.Rows, i)
			if x != y {
				fmt.Fprintf(&b, "  row %d\n    vdb:       %s\n    reference: %s\n", i, x, y)
				n++
			}
		}
		if len(m.Minimal) > 0 {
			fmt.Fprintf(&b, "  minimal case (%d steps)", len(m.Minimal))
			if m.File != "" {
				fmt.Fprintf(&b, ", written to %s", m.File)
			}
			fmt.Fprintln(&b, ":")
			for _, s := range m.Minimal {
				fmt.Fprintf(&b, "    %s\n", line(s))
			}
		}
	}
	return b.String()
}

func at(rows []string, i int) string {
	if i < len(rows) {
		return rows[i]
	}
	return "(none)"
}

func line(s Step) string {
	j, _ := json.Marshal(s)
	return string(j)
}

// Config is a run's configuration.
type Config struct {
	Steps       int
	Modes       []string // single, source, concurrency
	Prepared    float64
	Regressions string // directory for minimal cases; empty: not written
	Shrink      int    // most attempts to shrink one mismatch; 0: do not shrink
	Progress    func(string)
}

// DefaultModes are the modes a release runs.
var DefaultModes = []string{"single", "source", "concurrency"}

// Run runs single mode over seeds, steps statements each.
func Run(env Env, seeds []int64, steps int) (*Report, error) {
	return RunWith(env, seeds, Config{Steps: steps, Modes: []string{"single"}, Prepared: 0.25, Shrink: 30})
}

// RunWith runs every mode of cfg over seeds.
func RunWith(env Env, seeds []int64, cfg Config) (*Report, error) {
	if len(cfg.Modes) == 0 {
		cfg.Modes = DefaultModes
	}
	if cfg.Steps <= 0 {
		cfg.Steps = 200
	}
	rep := &Report{}
	for _, seed := range seeds {
		for _, mode := range cfg.Modes {
			rep.Seeds++
			m, n, err := runCase(env, cfg, seed, mode)
			rep.Steps += n
			if err != nil {
				return rep, fmt.Errorf("oracle: seed %d (%s): %w", seed, mode, err)
			}
			if m != nil {
				rep.Mismatches = append(rep.Mismatches, *m)
			}
			if cfg.Progress != nil {
				what := "matches"
				if m != nil {
					what = fmt.Sprintf("DIFFERS at step %d (%s)", m.Step, m.What)
				}
				cfg.Progress(fmt.Sprintf("seed %d %s: %d statements, %s", seed, mode, n, what))
			}
		}
	}
	return rep, nil
}

func steps(s *Schema, cfg Config, seed int64, mode string) ([]Step, error) {
	switch mode {
	case "single", "source":
		return Generate(s, seed, Options{Steps: cfg.Steps, SourceWrites: mode == "source", Prepared: cfg.Prepared}), nil
	case "concurrency":
		return generateConcurrent(s, seed, cfg.Steps), nil
	}
	return nil, fmt.Errorf("unknown mode %q", mode)
}

// Seed creates and fills a seed's tables on the Source and the reference and
// waits until VDB has them.
func Seed(env Env, s *Schema) error {
	for _, db := range []*sql.DB{env.Source, env.Reference} {
		c, err := openSession(db, []string{"SET TimeZone = 'UTC'", "SET DateStyle = 'ISO, MDY'"})
		if err != nil {
			return err
		}
		for _, q := range append(s.DDL(), s.Rows()...) {
			if err := c.simple(q); err != nil {
				c.close()
				return fmt.Errorf("%.120s: %w", q, err)
			}
		}
		c.close()
	}
	if env.WaitTables != nil {
		return env.WaitTables(prefix)
	}
	return nil
}

// checksums summarises tables in a new session.
func checksums(db *sql.DB, s *Schema, tables []string) (map[string]string, error) {
	c, err := openSession(db, s.Settings())
	if err != nil {
		return nil, err
	}
	defer c.close()
	out := map[string]string{}
	for _, t := range tables {
		r := run(c, Step{SQL: s.Checksum(t), Kind: Read}, nil)
		if r.Timeout {
			return nil, fmt.Errorf("checksum of %s timed out", t)
		}
		out[t] = strings.Join(r.Rows, ";") + r.Err
	}
	return out, nil
}

// outcome is how a case ended.
type outcome struct {
	step     int
	v, r     Result
	bad      bool
	executed int
}

// execute seeds the tables and runs the steps, stopping at the first difference.
func executeCase(env Env, s *Schema, list []Step) (outcome, error) {
	var o outcome
	if err := Seed(env, s); err != nil {
		return o, err
	}
	writable := slices.DeleteFunc(s.Tables(), func(t string) bool { return t == "orc_s" })
	before, err := checksums(env.Source, s, writable)
	if err != nil {
		return o, err
	}
	vs, rs := map[int]*session{}, map[int]*session{}
	closeAll := func() {
		for _, m := range []map[int]*session{vs, rs} {
			for k, c := range m {
				c.close()
				delete(m, k)
			}
		}
	}
	defer closeAll()
	for i, st := range list {
		switch st.Kind {
		case SourceWrite, SourceDDL:
			targets := []*sql.DB{env.Source}
			if st.Kind == SourceWrite {
				targets = append(targets, env.Reference)
			}
			var errs []string
			for _, db := range targets {
				e := ""
				if _, err := db.Exec(st.SQL); err != nil {
					e = err.Error()
				}
				errs = append(errs, e)
			}
			if len(errs) == 2 && (errs[0] == "") != (errs[1] == "") {
				return o, fmt.Errorf("the Source and the reference disagree on %s: %q / %q", st.SQL, errs[0], errs[1])
			}
			continue
		}
		v, r := vs[st.Session], rs[st.Session]
		if v == nil {
			if v, err = openSession(env.VDB, s.Settings()); err != nil {
				// A login or a setting VDB does not take is a difference too.
				o.step, o.bad, o.v = i, true, Result{Err: "cannot open a session: " + err.Error()}
				return o, nil
			}
			vs[st.Session] = v
			if r, err = openSession(env.Reference, s.Settings()); err != nil {
				return o, err
			}
			rs[st.Session] = r
		}
		var sums []string
		if st.Kind == Write || st.Kind == DDL {
			for _, t := range st.Tables {
				sums = append(sums, s.Checksum(t))
			}
		}
		a, b := run(v, st, sums), run(r, st, sums)
		o.executed++
		if !Equal(a, b) || a.Timeout {
			o.step, o.v, o.r, o.bad = i, a, b, true
			return o, nil
		}
	}
	closeAll()
	// The committed contents at the end, and the Source left as it was.
	o.step = len(list) - 1
	all := s.Tables()
	v, err := checksums(env.VDB, s, all)
	if err != nil {
		return o, err
	}
	r, err := checksums(env.Reference, s, all)
	if err != nil {
		return o, err
	}
	after, err := checksums(env.Source, s, writable)
	if err != nil {
		return o, err
	}
	for _, t := range all {
		if v[t] != r[t] {
			o.bad, o.v, o.r = true, Result{Sums: []string{t, v[t]}}, Result{Sums: []string{t, r[t]}}
			return o, nil
		}
	}
	for _, t := range writable {
		if after[t] != before[t] {
			o.bad, o.v, o.r = true, Result{Sums: []string{"Source changed: " + t, after[t]}}, Result{Sums: []string{"Source changed: " + t, before[t]}}
			return o, nil
		}
	}
	return o, nil
}

func runCase(env Env, cfg Config, seed int64, mode string) (*Mismatch, int, error) {
	s := NewSchema(seed)
	list, err := steps(s, cfg, seed, mode)
	if err != nil {
		return nil, 0, err
	}
	o, err := executeCase(env, s, list)
	if err != nil || !o.bad {
		return nil, o.executed, err
	}
	m := &Mismatch{Seed: seed, Mode: mode, Step: o.step, SQL: list[o.step].SQL, What: What(o.v, o.r), VDB: o.v, Ref: o.r}
	m.Signature = signature(mode, list[o.step], m.What)
	if cfg.Shrink > 0 {
		m.Minimal = shrink(env, s, list[:o.step+1], m.What, cfg.Shrink)
	} else {
		m.Minimal = list[:o.step+1]
	}
	if cfg.Regressions != "" {
		m.File = writeRegression(cfg.Regressions, m)
	}
	return m, o.executed, nil
}

// signature groups mismatches: the mode, the statement's first words, and what
// differs.
func signature(mode string, st Step, what string) string {
	f := strings.Fields(st.SQL)
	return mode + " / " + strings.Join(f[:min(3, len(f))], " ") + " / " + what
}

// shrink removes steps the failure does not need, by delta debugging. The last
// step is kept.
func shrink(env Env, s *Schema, list []Step, what string, attempts int) []Step {
	if len(list) <= 1 {
		return list
	}
	last, rest := list[len(list)-1], list[:len(list)-1]
	n := 0
	fails := func(cand []Step) bool {
		n++
		o, err := executeCase(env, s, append(slices.Clone(cand), last))
		return err == nil && o.bad && What(o.v, o.r) == what
	}
	for chunk := max(len(rest)/2, 1); chunk >= 1 && n < attempts; chunk /= 2 {
		for i := 0; i < len(rest) && n < attempts; {
			try := append(slices.Clone(rest[:i]), rest[min(i+chunk, len(rest)):]...)
			if fails(try) {
				rest = try
			} else {
				i += chunk
			}
		}
	}
	return append(rest, last)
}

// writeRegression writes a minimal case: a header and one step per line.
func writeRegression(dir string, m *Mismatch) string {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return ""
	}
	name := filepath.Join(dir, fmt.Sprintf("seed%d-%s-step%d.jsonl", m.Seed, m.Mode, m.Step))
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\nseed %d\n", m.Signature, m.Seed)
	for _, s := range m.Minimal {
		fmt.Fprintln(&b, line(s))
	}
	if err := os.WriteFile(name, []byte(b.String()), 0o644); err != nil {
		return ""
	}
	return name
}

// Replay runs a regression file. It returns a mismatch, or nil when the case
// passes.
func Replay(env Env, file string) (*Mismatch, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	var seed int64
	var list []Step
	for _, l := range strings.Split(string(data), "\n") {
		switch {
		case strings.HasPrefix(l, "seed "):
			if _, err := fmt.Sscanf(l, "seed %d", &seed); err != nil {
				return nil, err
			}
		case strings.HasPrefix(l, "{"):
			var st Step
			if err := json.Unmarshal([]byte(l), &st); err != nil {
				return nil, fmt.Errorf("%q: %w", l, err)
			}
			list = append(list, st)
		}
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("no steps")
	}
	o, err := executeCase(env, NewSchema(seed), list)
	if err != nil || !o.bad {
		return nil, err
	}
	return &Mismatch{Seed: seed, Step: o.step, SQL: list[o.step].SQL, What: What(o.v, o.r), VDB: o.v, Ref: o.r, File: file}, nil
}
