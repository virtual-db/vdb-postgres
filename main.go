// Command vdb-postgres is VDB for Postgres. It runs a PostgreSQL server of its
// own, copies the Source's schema and accounts into it, and wires vdb-core and
// vdb-postgres-engine to it. Clients connect with their Source credentials.
package main

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	core "github.com/virtual-db/vdb-core"
	engine "github.com/virtual-db/vdb-postgres-engine"

	"github.com/virtual-db/vdb-postgres/internal/config"
	"github.com/virtual-db/vdb-postgres/internal/login"
	"github.com/virtual-db/vdb-postgres/internal/postgres"
	"github.com/virtual-db/vdb-postgres/internal/schema"
	"github.com/virtual-db/vdb-postgres/internal/source"
)

// version is set at build time with -ldflags "-X main.version=<tag>".
var version = "dev"

func main() {
	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Println(version)
		return
	}
	cfg, err := config.FromEnv()
	if err != nil {
		slog.Error("vdb-postgres: configuration", "pkg", "main", "err", err)
		os.Exit(2)
	}
	options := &slog.HandlerOptions{Level: cfg.LogLevel}
	var handler slog.Handler = slog.NewJSONHandler(os.Stderr, options)
	if cfg.LogText {
		handler = slog.NewTextHandler(os.Stderr, options)
	}
	slog.SetDefault(slog.New(handler))
	if err := run(cfg); err != nil {
		slog.Error("vdb-postgres stopped", "pkg", "main", "err", err)
		os.Exit(1)
	}
}

// run builds the environment in order and serves until a signal or a failure.
// The client port opens last, so an open port means VDB is ready.
func run(cfg config.Config) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	started := time.Now()

	server := &postgres.Server{Bin: cfg.PGBin, Data: cfg.DataDir, Run: cfg.RunDir,
		MaxConnections: cfg.MaxConnections, SharedBuffers: cfg.SharedBuffers, Log: os.Stderr}
	if err := server.Init(ctx); err != nil {
		return err
	}
	src, err := source.New(cfg.Source, cfg.RunDir)
	if err != nil {
		return err
	}
	databases, err := src.Databases(ctx)
	if err != nil {
		return err
	}
	if len(databases) == 0 {
		return errors.New("the Source has no database the account may connect to")
	}

	e := cfg.Engine
	e.Socket, e.Server, e.SourceDSN = server.EngineSocket(), server.Socket(), src.DSN()
	e.Login = (&login.Login{Source: src, AskPassword: cfg.AskPassword, AllowTrust: cfg.AllowTrust}).Check
	if cfg.CertFile != "" {
		cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
		if err != nil {
			return fmt.Errorf("the client TLS certificate: %w", err)
		}
		e.ClientTLS = &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12, NextProtos: []string{"postgresql"}}
	}

	// The server's first start sets up its template; vdb.so is loaded from the second.
	defer server.Stop()
	if err := server.Start(ctx); err != nil {
		return err
	}
	if err := server.Setup(ctx, "template1"); err != nil {
		return fmt.Errorf("setting up VDB's PostgreSQL (is vdb.so installed?): %w", err)
	}
	server.Stop()

	app := core.New(e.CoreConfig())
	driver, err := engine.NewDriver(e, app.DriverAPI())
	if err != nil {
		return err
	}
	app.UseDriver(driver)
	ran := make(chan error, 1)
	go func() { ran <- app.Run() }()
	defer app.Stop()

	if err := server.Load(); err != nil {
		return err
	}
	if err := server.Start(ctx); err != nil {
		return err
	}

	keeper := &keeper{source: src, vdb: server, home: databases[0].Name}
	if err := keeper.first(ctx); err != nil {
		return fmt.Errorf("copying the accounts: %w", err)
	}
	copier := &schema.Copier{Source: src, VDB: server, SequenceGap: cfg.SequenceGap, TrustTextOrder: cfg.TrustTextOrder}
	for _, d := range databases {
		if err := copier.Database(ctx, d); err != nil {
			return err
		}
		if err := keeper.watch(ctx, d.Name); err != nil {
			return err
		}
	}
	slog.Info("ready", "pkg", "main", "version", version, "databases", len(databases), "seconds", time.Since(started).Seconds())

	go keeper.pollAccounts(ctx, cfg.AccountPoll)
	go keeper.pollSchema(ctx, cfg.SchemaPoll)
	served := make(chan error, 1)
	go func() { served <- driver.ServeClients(cfg.Listen) }()

	select {
	case <-ctx.Done():
		return nil
	case err := <-served:
		if err == nil || ctx.Err() != nil { // closed by a shutdown
			return nil
		}
		return fmt.Errorf("the client port: %w", err)
	case <-server.Done():
		if ctx.Err() != nil {
			return nil
		}
		return errors.New("VDB's PostgreSQL stopped; the changes it held are gone")
	case err := <-ran:
		return err
	}
}
