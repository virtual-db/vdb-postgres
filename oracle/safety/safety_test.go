package safety

import (
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	log := `user=vdb_svc LOG:  statement: BEGIN
user=vdb_svc LOG:  execute s1: SELECT 'drop table' FROM "create"
	WHERE x = 1
user=vdb_svc LOG:  statement: COPY t TO STDOUT
user=app LOG:  statement: DELETE FROM t
user=vdb_svc LOG:  statement: SELECT 1; DROP TABLE t
user=vdb_svc LOG:  statement: UPDATE t SET a = 1
user=vdb_svc LOG:  statement: SELECT nextval('s')
`
	f, seen, _, err := Check(strings.NewReader(log), "vdb_svc", nil)
	if err != nil {
		t.Fatal(err)
	}
	if seen != 6 || len(f) != 3 {
		t.Fatalf("seen %d, findings %v", seen, f)
	}
}
