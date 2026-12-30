// exec.go: the executor and the comparer. A step runs on one session of VDB and
// the same session of the reference. Compared are: rows (sorted unless the
// statement orders them completely), column names and types, the command tag
// with its row count, the error (SQLSTATE, message, detail, constraint, table,
// column), notices and warnings, the transaction status, and after a write the
// checksum of every table it changes. ctid is never selected: a Source row's
// ctid differs in VDB by design. Values of identity columns are never compared:
// VDB's sequences start above a gap by design.
package oracle

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
)

// Result is one statement's outcome.
type Result struct {
	Rows    []string
	Columns []string // name:type per column
	Tag     string   // command tag, with the number of rows
	Err     string   // SQLSTATE and message, detail, constraint, table, column
	Notices []string // notices and warnings
	Status  byte     // transaction status after the statement
	Sums    []string // checksums of the tables a write changed
	Timeout bool
}

func (r Result) short() string {
	switch {
	case r.Timeout:
		return "did not finish in time"
	case r.Err != "":
		return fmt.Sprintf("error %s, status %c, notices %q", r.Err, r.Status, r.Notices)
	}
	s := fmt.Sprintf("%q, %d rows, status %c", r.Tag, len(r.Rows), r.Status)
	if len(r.Rows) > 0 && len(r.Rows) <= 5 {
		s += " " + strings.Join(r.Rows, " | ")
	}
	if len(r.Notices) > 0 {
		s += fmt.Sprintf(", notices %q", r.Notices)
	}
	if len(r.Sums) > 0 {
		s += fmt.Sprintf(", tables %v", r.Sums)
	}
	return s
}

// stepTimeout bounds one statement; a statement that waits longer on one side
// than on the other is a difference too.
const stepTimeout = 20 * time.Second

func run(s *session, st Step, sums []string) Result {
	ctx, cancel := context.WithTimeout(context.Background(), stepTimeout)
	defer cancel()
	takeNotices(s.pc)
	res := execute(ctx, s, st)
	if res.Timeout {
		return res
	}
	res.Notices = takeNotices(s.pc)
	res.Status = s.pc.TxStatus()
	if res.Err == "" {
		for _, q := range sums {
			out := execute(ctx, s, Step{SQL: q})
			if out.Err != "" || out.Timeout {
				res.Sums = append(res.Sums, "error "+out.Err)
				continue
			}
			res.Sums = append(res.Sums, strings.Join(out.Rows, ";"))
		}
		takeNotices(s.pc)
	}
	return res
}

func execute(ctx context.Context, s *session, st Step) Result {
	var res Result
	add := func(fields []pgconn.FieldDescription, values [][]byte) {
		parts := make([]string, len(values))
		for i, v := range values {
			if v == nil {
				parts[i] = `\N`
			} else {
				parts[i] = fmt.Sprintf("%q", v)
			}
		}
		res.Rows = append(res.Rows, strings.Join(parts, ","))
	}
	columns := func(fields []pgconn.FieldDescription) {
		res.Columns = res.Columns[:0]
		for _, f := range fields {
			res.Columns = append(res.Columns, f.Name+":"+s.typeName(f.DataTypeOID, f.TypeModifier))
		}
	}
	read := func(rr *pgconn.ResultReader) error {
		var fields []pgconn.FieldDescription
		for rr.NextRow() {
			fields = rr.FieldDescriptions()
			add(fields, rr.Values())
		}
		if fields == nil {
			fields = rr.FieldDescriptions()
		}
		fields = slices.Clone(fields)
		tag, err := rr.Close()
		res.Tag = tag.String()
		columns(fields)
		return err
	}
	var err error
	switch {
	case st.Copy != "":
		var tag pgconn.CommandTag
		tag, err = s.pc.CopyFrom(ctx, strings.NewReader(st.Copy), st.SQL)
		res.Tag = tag.String()
	case st.Params != nil:
		params := make([][]byte, len(st.Params))
		for i, p := range st.Params {
			params[i] = []byte(p)
		}
		err = read(s.pc.ExecParams(ctx, st.SQL, params, nil, nil, nil))
	case st.Prepared:
		if _, err = s.pc.Prepare(ctx, "orc_stmt", st.SQL, nil); err == nil {
			err = read(s.pc.ExecPrepared(ctx, "orc_stmt", nil, nil, nil))
			if !s.pc.IsClosed() {
				status := s.pc.TxStatus()
				if status != 'E' {
					_ = s.pc.Deallocate(ctx, "orc_stmt")
				} else {
					s.types["dealloc"] = "pending"
				}
			}
		}
	default:
		mrr := s.pc.Exec(ctx, st.SQL)
		for mrr.NextResult() {
			if e := read(mrr.ResultReader()); e != nil {
				err = e
			}
		}
		if e := mrr.Close(); e != nil {
			err = e
		}
	}
	// A prepared statement left over by an aborted transaction goes once the
	// session takes statements again.
	if s.types["dealloc"] != "" && !s.pc.IsClosed() && s.pc.TxStatus() != 'E' {
		_ = s.pc.Deallocate(ctx, "orc_stmt")
		delete(s.types, "dealloc")
	}
	if err != nil {
		if ctx.Err() != nil {
			return Result{Timeout: true, Err: "timeout"}
		}
		var pe *pgconn.PgError
		if errors.As(err, &pe) {
			res.Err = fmt.Sprintf("%s %s: %s", pe.Severity, pe.Code, pe.Message)
			res.Err += detailOf(pe.Detail)
			for _, x := range []string{pe.ConstraintName, pe.TableName, pe.ColumnName} {
				if x != "" {
					res.Err += " [" + x + "]"
				}
			}
		} else {
			res.Err = err.Error()
		}
		res.Rows, res.Tag, res.Columns = nil, "", nil
		return res
	}
	if !st.Ordered {
		sort.Strings(res.Rows)
	}
	return res
}

// What is the part of an outcome two results differ in, or "".
func What(a, b Result) string {
	switch {
	case a.Timeout != b.Timeout:
		return "wait"
	case a.Err != b.Err:
		return "error"
	case a.Status != b.Status:
		return "transaction status"
	case !slices.Equal(a.Notices, b.Notices):
		return "notices"
	case a.Tag != b.Tag:
		return "row count"
	case !slices.Equal(a.Rows, b.Rows):
		return "rows"
	case !slices.Equal(a.Columns, b.Columns):
		return "columns"
	case !slices.Equal(a.Sums, b.Sums):
		return "table contents"
	}
	return ""
}

// Equal reports whether two outcomes match.
func Equal(a, b Result) bool { return What(a, b) == "" }
