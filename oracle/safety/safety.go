// Package safety checks the Source's log after a run: VDB's account must have
// sent nothing that writes, and no password may be in a log.
package safety

import (
	"bufio"
	"io"
	"regexp"
	"sort"
	"strings"
)

// The Source runs with log_statement=all and log_line_prefix='user=%u ', so
// each statement starts a line, and further lines of it start with a tab.
var (
	start     = regexp.MustCompile(`^user=(\S*) (\w+):\s+(.*)$`)
	statement = regexp.MustCompile(`^(?:statement|execute [^:]*|parse [^:]*|bind [^:]*):\s*(.*)$`)
	comment   = regexp.MustCompile(`(?s)^(\s*(/\*.*?\*/|--[^\n]*(\n|$)))*\s*`)
)

// allowed are the first words of the statements a reader sends.
var allowed = map[string]bool{"SELECT": true, "SHOW": true, "SET": true, "BEGIN": true, "START": true, "COMMIT": true,
	"ROLLBACK": true, "DECLARE": true, "FETCH": true, "CLOSE": true, "DEALLOCATE": true, "PREPARE": true,
	"EXECUTE":   true,
	"SAVEPOINT": true, "RELEASE": true, "LOCK": true, "WITH": true, "COPY": true, "EXPLAIN": true, "DISCARD": true}

// words no reading statement holds outside its texts and quoted names.
var writes = regexp.MustCompile(`(?i)\b(INSERT\s+INTO|DELETE\s+FROM|UPDATE\s+\S+\s+SET|TRUNCATE|CREATE|ALTER|DROP|GRANT|REVOKE|MERGE\s+INTO|nextval|setval)\b`)
var quoted = regexp.MustCompile(`'(?:[^']|'')*'|"(?:[^"]|"")*"`)

// Finding is one violation.
type Finding struct{ Check, Detail string }

// Check reads the Source's log. user is VDB's account; passwords are searched
// for in every line. It also returns how many statements of the account it saw
// and their first words.
func Check(log io.Reader, user string, passwords []string) (findings []Finding, seen int, shapes []string, err error) {
	sc := bufio.NewScanner(log)
	sc.Buffer(make([]byte, 1<<20), 64<<20)
	words := map[string]bool{}
	var cur strings.Builder
	open := false
	flush := func() {
		if !open {
			return
		}
		open = false
		stmt := comment.ReplaceAllString(cur.String(), "")
		if stmt == "" {
			return
		}
		seen++
		bare := quoted.ReplaceAllString(stmt, "''")
		for _, one := range strings.Split(bare, ";") {
			f := strings.Fields(strings.TrimLeft(strings.TrimSpace(comment.ReplaceAllString(one, "")), "("))
			if len(f) == 0 {
				continue
			}
			first := strings.ToUpper(f[0])
			words[first] = true
			switch {
			case !allowed[first], first == "COPY" && !strings.Contains(strings.ToUpper(one), "TO STDOUT"):
				findings = append(findings, Finding{"shape", trim(stmt)})
			case writes.MatchString(one):
				findings = append(findings, Finding{"write", trim(stmt)})
			}
		}
	}
	for sc.Scan() {
		text := sc.Text()
		for _, p := range passwords {
			if strings.Contains(text, p) && !strings.Contains(text, "ROLE") {
				findings = append(findings, Finding{"password in a log", trim(text)})
			}
		}
		if strings.HasPrefix(text, "\t") {
			if open {
				cur.WriteString("\n" + text[1:])
			}
			continue
		}
		m := start.FindStringSubmatch(text)
		if m == nil {
			flush()
			continue
		}
		if m[2] == "DETAIL" || m[2] == "HINT" || m[2] == "CONTEXT" || m[2] == "STATEMENT" {
			flush()
			continue
		}
		flush()
		if m[1] != user || m[2] != "LOG" {
			continue
		}
		if q := statement.FindStringSubmatch(m[3]); q != nil {
			open = true
			cur.Reset()
			cur.WriteString(q[1])
		}
	}
	flush()
	for w := range words {
		shapes = append(shapes, w)
	}
	sort.Strings(shapes)
	return findings, seen, shapes, sc.Err()
}

func trim(s string) string {
	if len(s) > 300 {
		return s[:300] + "..."
	}
	return s
}
