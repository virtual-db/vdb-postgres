// Package source is how the product reaches the Source: its address and TLS,
// and the catalog queries the schema copy and the polls need. It only reads.
package source

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/virtual-db/vdb-postgres/internal/config"
)

// Source is the Source, as VDB's service account sees it.
type Source struct {
	c config.Source
}

// New settles the TLS mode as libpq does: a CA file makes prefer and require
// check the certificate chain, as verify-ca does.
func New(c config.Source) (*Source, error) {
	if c.CAFile == "" {
		if c.TLSMode == "verify-ca" || c.TLSMode == "verify-full" {
			return nil, fmt.Errorf("VDB_SOURCE_TLS=%s needs VDB_SOURCE_CA_FILE", c.TLSMode)
		}
		return &Source{c: c}, nil
	}
	if c.TLSMode == "prefer" || c.TLSMode == "require" {
		c.TLSMode = "verify-ca"
	}
	return &Source{c: c}, nil
}

// Address is host:port.
func (s *Source) Address() string { return s.c.Host + ":" + strconv.Itoa(s.c.Port) }

// TLS is the client side of TLS to the Source; nil when TLS is off. With
// optional, a Source without TLS, or a failed handshake, is retried without it.
func (s *Source) TLS() (config *tls.Config, optional bool, err error) {
	if s.c.TLSMode == "disable" {
		return nil, false, nil
	}
	config = &tls.Config{ServerName: s.c.Host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}
	if s.c.TLSMode == "prefer" || s.c.TLSMode == "require" {
		return config, s.c.TLSMode == "prefer", nil
	}
	pem, err := os.ReadFile(s.c.CAFile)
	if err != nil {
		return nil, false, fmt.Errorf("VDB_SOURCE_CA_FILE: %w", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		return nil, false, fmt.Errorf("%s holds no certificate", s.c.CAFile)
	}
	if s.c.TLSMode == "verify-full" {
		config.RootCAs, config.InsecureSkipVerify = roots, false
		return config, false, nil
	}
	// verify-ca: the chain, not the host name.
	config.VerifyConnection = func(cs tls.ConnectionState) error {
		inter := x509.NewCertPool()
		for _, c := range cs.PeerCertificates[1:] {
			inter.AddCert(c)
		}
		_, err := cs.PeerCertificates[0].Verify(x509.VerifyOptions{Roots: roots, Intermediates: inter})
		return err
	}
	return config, false, nil
}

func quote(v string) string {
	return "'" + strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(v) + "'"
}

// params are the libpq keywords without database and password.
func (s *Source) params() string {
	p := "host=" + quote(s.c.Host) + " port=" + strconv.Itoa(s.c.Port) + " user=" + quote(s.c.User) +
		" sslmode=" + s.c.TLSMode + " connect_timeout=10"
	if s.c.CAFile != "" {
		p += " sslrootcert=" + quote(s.c.CAFile)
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
