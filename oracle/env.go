// Package oracle compares VDB for Postgres with a plain PostgreSQL 18, the
// reference. See oracle.go.
//
// env.go: connections to the three servers of a run.
package oracle

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"
)

// Env holds the three servers. The three pools must come from Open and log in
// as the same role, which may create tables in the database: it owns every
// table the oracle makes.
type Env struct {
	Source, VDB, Reference *sql.DB
	// WaitTables is called after the tables named prefix_* were created anew on
	// the Source and the reference. It must return when VDB has them with an
	// empty Delta. VDB for Postgres copies the Source's schema at start, so this
	// means restarting VDB and waiting until it accepts a login.
	WaitTables func(prefix string) error
}

// notices holds the notices each connection has received since they were last taken.
var notices sync.Map // *pgconn.PgConn -> []string

// Open opens a pool to one server. dsn is a libpq connection string or URL.
func Open(dsn string) (*sql.DB, error) {
	cfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("oracle: %w", err)
	}
	cfg.OnNotice = func(c *pgconn.PgConn, n *pgconn.Notice) {
		old, _ := notices.Load(c)
		list, _ := old.([]string)
		notices.Store(c, append(list, n.Severity+" "+n.Code+" "+n.Message+detailOf(n.Detail)))
	}
	db := stdlib.OpenDB(*cfg)
	// No idle connections: a restarted VDB must not be reached over an old one.
	db.SetMaxIdleConns(0)
	db.SetMaxOpenConns(16)
	return db, nil
}

func detailOf(d string) string {
	if d == "" {
		return ""
	}
	return " (" + d + ")"
}

func takeNotices(c *pgconn.PgConn) []string {
	v, ok := notices.LoadAndDelete(c)
	if !ok {
		return nil
	}
	return v.([]string)
}

// WaitReady polls until the server accepts a login.
func WaitReady(db *sql.DB, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		err := db.PingContext(ctx)
		cancel()
		if err == nil {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("oracle: not ready after %s: %w", timeout, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// session is one connection to one server.
type session struct {
	sc    *sql.Conn
	pc    *pgconn.PgConn
	types map[string]string // oid/typmod -> name; object ids differ between servers
	db    *sql.DB
}

func openSession(db *sql.DB, settings []string) (*session, error) {
	sc, err := db.Conn(context.Background())
	if err != nil {
		return nil, err
	}
	s := &session{sc: sc, db: db, types: map[string]string{}}
	if err := sc.Raw(func(dc any) error {
		s.pc = dc.(*stdlib.Conn).Conn().PgConn()
		return nil
	}); err != nil {
		sc.Close()
		return nil, err
	}
	for _, q := range settings {
		if err := s.simple(q); err != nil {
			s.close()
			return nil, fmt.Errorf("%s: %w", q, err)
		}
	}
	takeNotices(s.pc)
	return s, nil
}

func (s *session) simple(q string) error {
	ctx, cancel := context.WithTimeout(context.Background(), stepTimeout)
	defer cancel()
	_, err := s.pc.Exec(ctx, q).ReadAll()
	return err
}

func (s *session) close() {
	takeNotices(s.pc)
	s.sc.Close() // not kept: MaxIdleConns is 0
}

// typeName names a result column's type. It asks on another connection, so the
// session's transaction is not touched.
func (s *session) typeName(oid uint32, mod int32) string {
	k := fmt.Sprintf("%d/%d", oid, mod)
	if n, ok := s.types[k]; ok {
		return n
	}
	var n string
	if err := s.db.QueryRow("SELECT format_type($1::oid, $2::int)", oid, mod).Scan(&n); err != nil {
		n = k
	}
	s.types[k] = n
	return n
}
