// Command oracle runs the oracle against a running Source, VDB and reference:
// first every regression file, then every mode over the seeds, then the safety
// check of the Source's log. It exits 0 when there is no mismatch and the
// Source is untouched, 1 on a mismatch or a safety finding, 2 when it cannot
// run.
package main

import (
	"bufio"
	"database/sql"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/virtual-db/vdb-postgres/oracle"
	"github.com/virtual-db/vdb-postgres/oracle/safety"
)

func main() {
	seeds := flag.Int("seeds", 5, "number of seeds, from 1")
	seedsFile := flag.String("seeds-file", "", "file of seed numbers, one per line (overrides -seeds)")
	steps := flag.Int("steps", 200, "steps per seed and mode")
	modes := flag.String("modes", strings.Join(oracle.DefaultModes, ","), "modes: single, source, concurrency")
	prepared := flag.Float64("prepared", 0.25, "share of statements run as prepared statements")
	shrink := flag.Int("shrink", 40, "most attempts to shrink one mismatch")
	sourceDSN := flag.String("source", env("ORACLE_SOURCE_DSN", "postgres://app:apppassword@127.0.0.1:13402/app"), "Source")
	vdbDSN := flag.String("vdb", env("ORACLE_VDB_DSN", "postgres://app:apppassword@127.0.0.1:13401/app"), "VDB")
	refDSN := flag.String("reference", env("ORACLE_REFERENCE_DSN", "postgres://app:apppassword@127.0.0.1:13403/app"), "reference")
	restart := flag.String("restart", env("ORACLE_RESTART", ""), "shell command that restarts VDB (required)")
	sourceLog := flag.String("source-log", "", "shell command that prints the Source's log, for the safety check")
	out := flag.String("out", "out", "directory for the report and new regression files")
	regressions := flag.String("regressions", "regressions", "directory of regression files to replay first")
	replay := flag.String("replay", "", "replay one regression file and exit")
	flag.Parse()

	if *restart == "" {
		fatal(fmt.Errorf("-restart is required: VDB copies the Source's schema only when it starts"))
	}
	list, err := seedList(*seeds, *seedsFile)
	if err != nil {
		fatal(err)
	}
	var dbs []*sql.DB
	for _, d := range []string{*sourceDSN, *vdbDSN, *refDSN} {
		db, err := oracle.Open(d)
		if err != nil {
			fatal(err)
		}
		if err := oracle.WaitReady(db, 3*time.Minute); err != nil {
			fatal(err)
		}
		dbs = append(dbs, db)
	}
	e := oracle.Env{Source: dbs[0], VDB: dbs[1], Reference: dbs[2]}
	e.WaitTables = func(string) error {
		cmd := exec.Command("sh", "-c", *restart)
		if b, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("restarting VDB: %w: %s", err, b)
		}
		return oracle.WaitReady(e.VDB, 2*time.Minute)
	}
	code := 0
	files := []string{*replay}
	if *replay == "" {
		files, _ = filepath.Glob(filepath.Join(*regressions, "*.jsonl"))
	}
	for _, f := range files {
		m, err := oracle.Replay(e, f)
		if err != nil {
			fatal(fmt.Errorf("%s: %w", f, err))
		}
		if m != nil {
			fmt.Printf("regression %s fails: step %d, %s differ\n  vdb:       %+v\n  reference: %+v\n", f, m.Step, m.What, m.VDB, m.Ref)
			code = 1
		} else {
			fmt.Printf("regression %s passes\n", f)
		}
	}
	if *replay != "" {
		os.Exit(code)
	}
	cfg := oracle.Config{Steps: *steps, Modes: strings.Split(*modes, ","), Prepared: *prepared, Shrink: *shrink,
		Regressions: filepath.Join(*out, "regressions"), Progress: func(s string) { fmt.Println(s) }}
	rep, err := oracle.RunWith(e, list, cfg)
	if rep != nil {
		fmt.Print(rep.String())
		_ = os.MkdirAll(*out, 0o755)
		_ = os.WriteFile(filepath.Join(*out, "report.txt"), []byte(rep.String()), 0o644)
		if len(rep.Mismatches) > 0 {
			code = 1
		}
	}
	if err != nil {
		fatal(err)
	}
	if *sourceLog != "" {
		cmd := exec.Command("sh", "-c", *sourceLog)
		pipe, err := cmd.StdoutPipe()
		if err != nil {
			fatal(err)
		}
		cmd.Stderr = cmd.Stdout
		if err := cmd.Start(); err != nil {
			fatal(err)
		}
		findings, seen, shapes, err := safety.Check(pipe, "vdb_svc", []string{"svcpassword", "apppassword"})
		if werr := cmd.Wait(); err == nil {
			err = werr
		}
		switch {
		case err != nil:
			fmt.Printf("safety: cannot read the Source's log: %v\n", err)
			code = 1
		case seen == 0:
			fmt.Println("safety: no statement of VDB's account is in the log: nothing was checked")
			code = 1
		case len(findings) == 0:
			fmt.Printf("safety: clean (%d statements of VDB's account: %s)\n", seen, strings.Join(shapes, " "))
		}
		for _, f := range findings[:min(len(findings), 50)] {
			fmt.Printf("safety: [%s] %s\n", f.Check, f.Detail)
			code = 1
		}
	}
	os.Exit(code)
}

func seedList(n int, file string) ([]int64, error) {
	var list []int64
	if file == "" {
		for i := 1; i <= n; i++ {
			list = append(list, int64(i))
		}
		return list, nil
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		v, err := strconv.ParseInt(line, 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%s: %q is not a seed", file, line)
		}
		list = append(list, v)
	}
	return list, sc.Err()
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func fatal(err error) {
	fmt.Fprintf(os.Stderr, "oracle: %v\n", err)
	os.Exit(2)
}
