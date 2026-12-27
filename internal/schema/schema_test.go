package schema

import (
	"strings"
	"testing"

	"github.com/virtual-db/vdb-postgres/internal/source"
)

func TestSequencesStartAboveTheSource(t *testing.T) {
	for _, c := range []struct {
		s    sequence
		want int64
	}{
		{sequence{Last: 5, Increment: 1, Min: 1, Max: 1<<63 - 1}, 1_000_005},
		{sequence{Last: 32000, Increment: 1, Min: 1, Max: 32767}, 32076}, // a tenth of what is left
		{sequence{Last: 7, Increment: 5, Min: 1, Max: 1<<31 - 1}, 1_000_007},
		{sequence{Last: -1, Increment: -1, Min: -1 << 62, Max: -1}, -1_000_001},
	} {
		if got := next(c.s, 1_000_000); got != c.want {
			t.Errorf("next(%+v) = %d, want %d", c.s, got, c.want)
		}
	}
}

func TestOnlyHarmlessSettingsAreCopied(t *testing.T) {
	if got := Setting("ROLE a", "statement_timeout=5s"); got != "ALTER ROLE a SET statement_timeout = '5s';\n" {
		t.Errorf("got %q", got)
	}
	if got := Setting("ROLE a", `search_path=app, "$user"`); got != "ALTER ROLE a SET search_path = app, \"$user\";\n" {
		t.Errorf("got %q", got)
	}
	for _, s := range []string{"session_preload_libraries=x", "local_preload_libraries=x", "vdb.local_text_order=off", "nonsense"} {
		if got := Setting("ROLE a", s); got != "" {
			t.Errorf("%q was copied: %q", s, got)
		}
	}
}

func TestCreateDatabase(t *testing.T) {
	q := createSQL(source.Database{Name: `a"b`, Owner: "o", Encoding: "UTF8", Provider: "i", Collate: "C", Ctype: "C", Locale: "en-US"})
	for _, part := range []string{`CREATE DATABASE "a""b"`, "LOCALE_PROVIDER icu ICU_LOCALE 'en-US'", "TEMPLATE template0"} {
		if !strings.Contains(q, part) {
			t.Errorf("%s lacks %s", q, part)
		}
	}
}
