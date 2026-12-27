// Package postgres runs VDB's own PostgreSQL server, which keeps the changed
// rows. Its data is thrown away at every start.
package postgres

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
)

// Admin is the only superuser of VDB's server. Clients can never log in as it.
const Admin = "vdb_admin"

//go:embed setup.sql
var setupSQL string

// Server is VDB's PostgreSQL.
type Server struct {
	Bin, Data, Run string
	MaxConnections int
	SharedBuffers  string
	Log            io.Writer

	cmd  *exec.Cmd
	done chan struct{}
	err  error
}

// SocketDir is where the server listens. Only the VDB user can enter it.
func (s *Server) SocketDir() string { return filepath.Join(s.Run, "pg") }

// Socket is the server's Unix socket.
func (s *Server) Socket() string { return filepath.Join(s.SocketDir(), ".s.PGSQL.5432") }

// EngineSocket is where vdb.so reaches the engine.
func (s *Server) EngineSocket() string { return filepath.Join(s.Run, "engine.sock") }

// marker names a data directory as one that VDB made and may remove.
const marker = "vdb-ephemeral"

// Init makes a new data directory.
func (s *Server) Init(ctx context.Context) error {
	if err := os.MkdirAll(s.SocketDir(), 0o700); err != nil {
		return err
	}
	entries, err := os.ReadDir(s.Data)
	switch {
	case errors.Is(err, os.ErrNotExist) || err == nil && len(entries) == 0:
	case err != nil:
		return err
	default:
		if _, err := os.Stat(filepath.Join(s.Data, marker)); err != nil {
			return fmt.Errorf("%s is not empty and VDB did not make it; point VDB_DATA_DIR elsewhere", s.Data)
		}
		for _, e := range entries { // the directory itself may be a mount
			if err := os.RemoveAll(filepath.Join(s.Data, e.Name())); err != nil {
				return err
			}
		}
	}
	out, err := exec.CommandContext(ctx, filepath.Join(s.Bin, "initdb"), "-D", s.Data, "-U", Admin, "-A", "trust",
		"--encoding=UTF8", "--locale=C.UTF-8", "--no-sync").CombinedOutput()
	if err != nil {
		return fmt.Errorf("initdb: %w: %s", err, out)
	}
	quote := func(v string) string { return "'" + strings.ReplaceAll(v, "'", "''") + "'" }
	// fsync and friends are off because nothing here outlives the process.
	conf := fmt.Sprintf(`
listen_addresses = ''
unix_socket_directories = %s
unix_socket_permissions = 0700
max_connections = %d
shared_buffers = %s
max_locks_per_transaction = 256
fsync = off
full_page_writes = off
synchronous_commit = off
wal_level = minimal
max_wal_senders = 0
include_if_exists = 'vdb.conf'
`, quote(s.SocketDir()), s.MaxConnections, quote(s.SharedBuffers))
	f, err := os.OpenFile(filepath.Join(s.Data, "postgresql.conf"), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(conf); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.Data, marker), nil, 0o600)
}

// Start runs the server and waits until it accepts connections.
func (s *Server) Start(ctx context.Context) error {
	s.cmd = exec.Command(filepath.Join(s.Bin, "postgres"), "-D", s.Data)
	s.cmd.Stdout, s.cmd.Stderr = s.Log, s.Log
	// A signal to the program's group must not reach the server before VDB stops it.
	s.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := s.cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	s.done = done
	go func(cmd *exec.Cmd) {
		s.err = cmd.Wait()
		close(done)
	}(s.cmd)
	for deadline := time.Now().Add(time.Minute); ; {
		c, err := s.Connect(ctx, "template1")
		if err == nil {
			return c.Close(ctx)
		}
		select {
		case <-done:
			return fmt.Errorf("PostgreSQL stopped while starting: %v", s.err)
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("PostgreSQL did not start: %w", err)
		}
	}
}

// Done is closed when the server has stopped.
func (s *Server) Done() <-chan struct{} { return s.done }

// Stop ends the server at once: nothing of it is kept.
func (s *Server) Stop() {
	if s.cmd == nil || s.cmd.Process == nil {
		return
	}
	_ = s.cmd.Process.Signal(syscall.SIGINT) // fast shutdown
	select {
	case <-s.done:
	case <-time.After(10 * time.Second):
		_ = s.cmd.Process.Signal(syscall.SIGQUIT)
		<-s.done
	}
}

// Load makes the server load vdb.so from its next start.
func (s *Server) Load() error {
	socket := strings.ReplaceAll(s.EngineSocket(), "'", "''")
	return os.WriteFile(filepath.Join(s.Data, "vdb.conf"), []byte(
		"shared_preload_libraries = 'vdb'\nsession_preload_libraries = 'vdb_login'\nvdb.socket = '"+socket+"'\n"), 0o600)
}

// Connect opens a session of VDB's own: no plugin hears of what it does.
func (s *Server) Connect(ctx context.Context, db string) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig("user=" + Admin + " port=5432 sslmode=disable")
	if err != nil {
		return nil, err
	}
	cfg.Host, cfg.Database = s.SocketDir(), db
	return pgx.ConnectConfig(ctx, cfg)
}

// Setup gives a database vdb's functions and makes new tables use them.
func (s *Server) Setup(ctx context.Context, db string) error {
	return s.Exec(ctx, db, setupSQL)
}

// Exec runs statements in one database.
func (s *Server) Exec(ctx context.Context, db, sql string) error {
	c, err := s.Connect(ctx, db)
	if err != nil {
		return err
	}
	defer c.Close(ctx)
	_, err = c.PgConn().Exec(ctx, sql).ReadAll()
	return err
}

// ScriptEnv is the environment psql takes to reach the server.
func (s *Server) ScriptEnv() []string {
	return []string{"PGHOST=" + s.SocketDir(), "PGPORT=5432", "PGUSER=" + Admin, "PGSSLMODE=disable"}
}
