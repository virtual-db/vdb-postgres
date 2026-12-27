// Package source is how the product reaches the Source: its address and TLS,
// and the catalog queries the schema copy and the polls need. It only reads.
package source

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/virtual-db/vdb-postgres/internal/config"
)

// Source is the Source, as VDB's service account sees it.
type Source struct {
	c      config.Source
	rootCA string // the file of certificates to trust; "" unless verify-full
}

// New prepares the TLS trust. dir is where a combined CA file may be written.
func New(c config.Source, dir string) (*Source, error) {
	s := &Source{c: c}
	if c.TLSMode != "verify-full" {
		return s, nil
	}
	s.rootCA = c.CABundle
	if c.CAFile == "" {
		return s, nil
	}
	all, err := os.ReadFile(c.CABundle)
	if err != nil {
		return nil, fmt.Errorf("the CA bundle: %w", err)
	}
	own, err := os.ReadFile(c.CAFile)
	if err != nil {
		return nil, fmt.Errorf("VDB_SOURCE_CA_FILE: %w", err)
	}
	s.rootCA = filepath.Join(dir, "source-ca.pem")
	return s, os.WriteFile(s.rootCA, append(append(all, '\n'), own...), 0o600)
}

// Address is host:port.
func (s *Source) Address() string { return s.c.Host + ":" + strconv.Itoa(s.c.Port) }

// TLS is the client side of TLS to the Source; nil when TLS is off.
func (s *Source) TLS() (*tls.Config, error) {
	switch s.c.TLSMode {
	case "disable":
		return nil, nil
	case "require":
		return &tls.Config{InsecureSkipVerify: true, ServerName: s.c.Host}, nil
	}
	pem, err := os.ReadFile(s.rootCA)
	if err != nil {
		return nil, fmt.Errorf("the CA bundle: %w", err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil, fmt.Errorf("%s holds no certificate", s.rootCA)
	}
	return &tls.Config{RootCAs: pool, ServerName: s.c.Host, MinVersion: tls.VersionTLS12}, nil
}

func quote(v string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
}

// params are the libpq keywords without database and password.
func (s *Source) params() string {
	p := "host=" + quote(s.c.Host) + " port=" + strconv.Itoa(s.c.Port) + " user=" + quote(s.c.User) +
		" sslmode=" + s.c.TLSMode + " connect_timeout=10"
	if s.rootCA != "" {
		p += " sslrootcert=" + quote(s.rootCA)
	}
	return p
}

// DSN is the connection string without a database, for the engine. It holds
// the password: never log it.
func (s *Source) DSN() string {
	if s.c.Password == "" {
		return s.params()
	}
	return s.params() + " password=" + quote(s.c.Password)
}

// ToolArgs are the connection string and environment pg_dump takes, so that the
// password is not on a command line.
func (s *Source) ToolArgs(db string) (dsn string, env []string) {
	env = []string{"PGOPTIONS=-c default_transaction_read_only=on"}
	if s.c.Password != "" {
		env = append(env, "PGPASSWORD="+s.c.Password)
	}
	return s.params() + " dbname=" + quote(db), env
}

// Connect opens a read-only connection to one database of the Source.
func (s *Source) Connect(ctx context.Context, db string) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig(s.DSN() + " dbname=" + quote(db))
	if err != nil {
		return nil, err
	}
	cfg.RuntimeParams["default_transaction_read_only"] = "on"
	cfg.RuntimeParams["row_security"] = "off" // a missing right is an error, never a short result
	cfg.RuntimeParams["search_path"] = "pg_catalog"
	return pgx.ConnectConfig(ctx, cfg)
}

// Database is one database of the Source and how it was created.
type Database struct {
	Name, Owner, Encoding, Provider, Collate, Ctype string
	Locale, ICURules                                string // Locale: ICU or builtin locale
}

// Databases lists what VDB copies: the configured databases, or every one the
// account may connect to. It also checks that the Source is PostgreSQL 18.
func (s *Source) Databases(ctx context.Context) ([]Database, error) {
	var first []string = s.c.Databases
	if len(first) == 0 {
		first = []string{"postgres", "template1"}
	}
	var c *pgx.Conn
	var err error
	for _, db := range first {
		if c, err = s.Connect(ctx, db); err == nil {
			break
		}
	}
	if err != nil {
		return nil, fmt.Errorf("cannot reach the Source at %s: %w", s.Address(), err)
	}
	defer c.Close(ctx)

	var version int
	if err := c.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version); err != nil {
		return nil, err
	}
	if version/10000 != 18 {
		return nil, fmt.Errorf("the Source is PostgreSQL %d; VDB supports PostgreSQL 18", version/10000)
	}

	rows, err := c.Query(ctx, `SELECT datname, pg_get_userbyid(datdba), pg_encoding_to_char(encoding), datlocprovider::text,
		datcollate, datctype, coalesce(datlocale, ''), coalesce(daticurules, '')
		FROM pg_database WHERE NOT datistemplate AND datallowconn AND has_database_privilege(oid, 'CONNECT') ORDER BY datname`)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Database])
	if err != nil {
		return nil, err
	}
	if len(s.c.Databases) == 0 {
		// Managed services have databases of their own that nobody can use.
		return slices.DeleteFunc(all, func(d Database) bool {
			return d.Name == "rdsadmin" || d.Name == "cloudsqladmin" || d.Name == "azure_maintenance"
		}), nil
	}
	var out []Database
	for _, name := range s.c.Databases {
		i := slices.IndexFunc(all, func(d Database) bool { return d.Name == name })
		if i < 0 {
			return nil, fmt.Errorf("VDB_SOURCE_DATABASES: %q is not a database the account may connect to", name)
		}
		out = append(out, all[i])
	}
	return out, nil
}
