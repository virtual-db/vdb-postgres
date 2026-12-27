package config

import (
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestDefaults(t *testing.T) {
	c, err := From(env(map[string]string{"VDB_SOURCE_HOST": "db", "VDB_SOURCE_USER": "vdb"}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Source.Port != 5432 || c.Source.TLSMode != "verify-full" || c.Listen != ":5432" || c.AllowTrust || c.AskPassword {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	if c.SequenceGap != 1_000_000 || c.Engine.BatchRows != 4096 || c.Engine.MemoryReserve != 0.10 {
		t.Fatalf("unexpected defaults: %+v", c)
	}
}

func TestErrorsNameTheVariable(t *testing.T) {
	_, err := From(env(map[string]string{"VDB_SOURCE_TLS": "maybe", "VDB_SOURCE_PORT": "0", "VDB_CLIENT_TLS_KEY_FILE": "k"}))
	for _, name := range []string{"VDB_SOURCE_HOST", "VDB_SOURCE_USER", "VDB_SOURCE_TLS", "VDB_SOURCE_PORT", "VDB_CLIENT_TLS_CERT_FILE"} {
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("error does not name %s: %v", name, err)
		}
	}
}

func TestDatabases(t *testing.T) {
	c, err := From(env(map[string]string{"VDB_SOURCE_HOST": "db", "VDB_SOURCE_USER": "vdb", "VDB_SOURCE_DATABASES": " app, shop ,"}))
	if err != nil || len(c.Source.Databases) != 2 || c.Source.Databases[1] != "shop" {
		t.Fatalf("%q %v", c.Source.Databases, err)
	}
}
