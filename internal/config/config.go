// Package config reads the settings of VDB for Postgres from the environment.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	engine "github.com/virtual-db/vdb-postgres-engine"
)

// Config is every setting of the product.
type Config struct {
	Source Source

	Listen         string // where clients connect
	CertFile       string // TLS to clients; both empty: none
	KeyFile        string
	AskPassword    bool // on TLS, ask for the password at once instead of relaying the login
	AllowTrust     bool // accept logins the Source asks no proof for
	SequenceGap    int64
	TrustTextOrder bool // use text indexes although the two servers' collations differ
	AccountPoll    time.Duration
	SchemaPoll     time.Duration
	MaxConnections int
	SharedBuffers  string
	PGBin          string
	DataDir        string
	RunDir         string
	LogLevel       slog.Level
	LogText        bool
	Engine         engine.Config // the engine's own settings; the product adds sockets, Source and login
}

// Source is how VDB reaches the Source.
type Source struct {
	Host      string
	Port      int
	User      string
	Password  string
	Databases []string // empty: every database the account may connect to
	TLSMode   string   // verify-full, require or disable
	CAFile    string   // trusted besides the system's and the cloud providers'
	CABundle  string
}

// FromEnv reads the settings. The error names the variable that is wrong.
func FromEnv() (Config, error) { return From(os.Getenv) }

// From reads the settings through get.
func From(get func(string) string) (Config, error) {
	r := &reader{get: get}
	c := Config{
		Source: Source{
			Host:     r.str("VDB_SOURCE_HOST", ""),
			Port:     r.number("VDB_SOURCE_PORT", 5432, 1, 65535),
			User:     r.str("VDB_SOURCE_USER", ""),
			Password: r.secret("VDB_SOURCE_PASSWORD"),
			TLSMode:  r.oneOf("VDB_SOURCE_TLS", "verify-full", "require", "disable"),
			CAFile:   r.str("VDB_SOURCE_CA_FILE", ""),
			CABundle: r.str("VDB_CA_BUNDLE", "/usr/share/vdb/ca/bundle.pem"),
		},
		Listen:         ":" + strconv.Itoa(r.number("VDB_LISTEN_PORT", 5432, 1, 65535)),
		CertFile:       r.str("VDB_CLIENT_TLS_CERT_FILE", ""),
		KeyFile:        r.str("VDB_CLIENT_TLS_KEY_FILE", ""),
		AskPassword:    r.oneOf("VDB_TLS_LOGIN", "relay", "password") == "password",
		AllowTrust:     r.oneOf("VDB_ALLOW_SOURCE_TRUST", "off", "on") == "on",
		SequenceGap:    int64(r.number("VDB_SEQUENCE_GAP", 1_000_000, 0, 1<<31)),
		TrustTextOrder: r.oneOf("VDB_SOURCE_TEXT_ORDER", "check", "trust") == "trust",
		AccountPoll:    r.duration("VDB_GRANT_POLL", 30*time.Second),
		SchemaPoll:     r.duration("VDB_SCHEMA_POLL", time.Minute),
		MaxConnections: r.number("VDB_MAX_CONNECTIONS", 100, 10, 10000),
		SharedBuffers:  r.str("VDB_SHARED_BUFFERS", "256MB"),
		PGBin:          r.str("VDB_PG_BIN", "/usr/local/pgsql/bin"),
		DataDir:        r.str("VDB_DATA_DIR", "/var/lib/vdb/data"),
		RunDir:         r.str("VDB_RUN_DIR", "/run/vdb"),
		LogText:        r.oneOf("VDB_LOG_FORMAT", "json", "text") == "text",
	}
	for _, d := range strings.Split(get("VDB_SOURCE_DATABASES"), ",") {
		if d = strings.TrimSpace(d); d != "" {
			c.Source.Databases = append(c.Source.Databases, d)
		}
	}
	if v := get("VDB_LOG_LEVEL"); v != "" {
		if err := c.LogLevel.UnmarshalText([]byte(v)); err != nil {
			r.fail("VDB_LOG_LEVEL", "must be debug, info, warn or error")
		}
	}

	e := engine.DefaultConfig()
	e.PluginDir = r.str("VDB_PLUGIN_DIR", "/var/lib/vdb/plugins")
	e.BatchRows = r.number("VDB_BATCH_ROWS", e.BatchRows, 0, 1<<30)
	e.BatchBytes = r.number("VDB_BATCH_BYTES", e.BatchBytes, 0, 1<<30)
	e.WriteBatch = r.number("VDB_INSERT_BATCH", e.WriteBatch, 0, 1<<20)
	e.ReadAhead = r.oneOf("VDB_SOURCE_READ_AHEAD", "on", "off") == "on"
	e.SnapshotIdle = r.duration("VDB_SOURCE_SNAPSHOT_IDLE_TIMEOUT", e.SnapshotIdle)
	e.SnapshotMaxAge = r.duration("VDB_SOURCE_SNAPSHOT_MAX_AGE", e.SnapshotMaxAge)
	e.SnapshotRelaxed = r.oneOf("VDB_SOURCE_SNAPSHOT_POLICY", "strict", "relaxed") == "relaxed"
	e.DeltaMaxBytes = uint64(r.number("VDB_DELTA_MAX_BYTES", 0, 0, 1<<62))
	e.MemoryReserve = 0.10
	if v := get("VDB_MEMORY_RESERVE"); v != "" {
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f <= 0 || f >= 1 {
			r.fail("VDB_MEMORY_RESERVE", "must be between 0 and 1")
		}
		e.MemoryReserve = f
	}
	e.Debug = c.LogLevel <= slog.LevelDebug
	c.Engine = e

	if c.Source.Host == "" {
		r.fail("VDB_SOURCE_HOST", "is required")
	}
	if c.Source.User == "" {
		r.fail("VDB_SOURCE_USER", "is required")
	}
	if (c.CertFile == "") != (c.KeyFile == "") {
		r.fail("VDB_CLIENT_TLS_CERT_FILE", "and VDB_CLIENT_TLS_KEY_FILE must be set together")
	}
	return c, errors.Join(r.errs...)
}

type reader struct {
	get  func(string) string
	errs []error
}

func (r *reader) fail(name, why string) { r.errs = append(r.errs, fmt.Errorf("%s %s", name, why)) }

func (r *reader) str(name, def string) string {
	if v := r.get(name); v != "" {
		return v
	}
	return def
}

// secret reads NAME, or the file NAME_FILE names.
func (r *reader) secret(name string) string {
	if v := r.get(name); v != "" {
		return v
	}
	path := r.get(name + "_FILE")
	if path == "" {
		return ""
	}
	b, err := os.ReadFile(path)
	if err != nil {
		r.fail(name+"_FILE", "cannot be read: "+err.Error())
	}
	return strings.TrimRight(string(b), "\r\n")
}

func (r *reader) number(name string, def, lo, hi int) int {
	v := r.get(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < lo || n > hi {
		r.fail(name, fmt.Sprintf("must be a number from %d to %d", lo, hi))
		return def
	}
	return n
}

func (r *reader) duration(name string, def time.Duration) time.Duration {
	v := r.get(name)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		r.fail(name, "must be a duration, such as 60s")
		return def
	}
	return d
}

// oneOf accepts def or one of others.
func (r *reader) oneOf(name, def string, others ...string) string {
	v := r.get(name)
	if v == "" || v == def {
		return def
	}
	for _, o := range others {
		if v == o {
			return v
		}
	}
	r.fail(name, "must be "+strings.Join(append([]string{def}, others...), " or "))
	return def
}
