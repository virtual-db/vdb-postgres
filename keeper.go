package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/virtual-db/vdb-postgres/internal/accounts"
	"github.com/virtual-db/vdb-postgres/internal/postgres"
	"github.com/virtual-db/vdb-postgres/internal/schema"
	"github.com/virtual-db/vdb-postgres/internal/source"
)

// keeper follows the Source after the copy: accounts and grants are applied as
// they change, and a change of schema is reported.
type keeper struct {
	source *source.Source
	vdb    *postgres.Server
	home   string // a Source database to read the roles in

	roles     accounts.Roles
	databases []string
	grants    map[string][]accounts.Grant
	schema    map[string]string
}

func (k *keeper) first(ctx context.Context) error {
	k.grants, k.schema = map[string][]accounts.Grant{}, map[string]string{}
	return k.syncRoles(ctx)
}

func (k *keeper) syncRoles(ctx context.Context) error {
	src, err := k.source.Connect(ctx, k.home)
	if err != nil {
		return err
	}
	defer src.Close(ctx)
	now, err := accounts.Read(ctx, src)
	if err != nil {
		return err
	}
	changes := accounts.Changes(k.roles, now)
	if len(changes) > 0 {
		vdb, err := k.vdb.Connect(ctx, "template1")
		if err != nil {
			return err
		}
		defer vdb.Close(ctx)
		accounts.Apply(ctx, vdb, changes)
	}
	k.roles = now
	return nil
}

// watch notes a database as it was copied.
func (k *keeper) watch(ctx context.Context, db string) error {
	src, err := k.source.Connect(ctx, db)
	if err != nil {
		return err
	}
	defer src.Close(ctx)
	if k.grants[db], err = accounts.ReadGrants(ctx, src); err != nil {
		return err
	}
	if k.schema[db], err = schema.Fingerprint(ctx, src); err != nil {
		return err
	}
	k.databases = append(k.databases, db)
	return nil
}

func (k *keeper) syncGrants(ctx context.Context, db string) error {
	src, err := k.source.Connect(ctx, db)
	if err != nil {
		return err
	}
	defer src.Close(ctx)
	now, err := accounts.ReadGrants(ctx, src)
	if err != nil {
		return err
	}
	if changes := accounts.GrantChanges(k.grants[db], now); len(changes) > 0 {
		vdb, err := k.vdb.Connect(ctx, db)
		if err != nil {
			return err
		}
		defer vdb.Close(ctx)
		accounts.Apply(ctx, vdb, changes)
	}
	k.grants[db] = now
	return nil
}

func every(ctx context.Context, d time.Duration, do func()) {
	t := time.NewTicker(d)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			do()
		}
	}
}

func (k *keeper) pollAccounts(ctx context.Context, d time.Duration) {
	every(ctx, d, func() {
		if err := k.syncRoles(ctx); err != nil {
			slog.Warn("cannot read the Source's roles", "pkg", "accounts", "err", err)
			return
		}
		for _, db := range k.databases {
			if err := k.syncGrants(ctx, db); err != nil {
				slog.Warn("cannot read the Source's grants", "pkg", "accounts", "database", db, "err", err)
			}
		}
	})
}

func (k *keeper) pollSchema(ctx context.Context, d time.Duration) {
	seen := map[string]string{}
	for db, sum := range k.schema {
		seen[db] = sum
	}
	every(ctx, d, func() {
		for db := range seen {
			src, err := k.source.Connect(ctx, db)
			if err != nil {
				slog.Warn("cannot read the Source's schema", "pkg", "schema", "database", db, "err", err)
				continue
			}
			sum, err := schema.Fingerprint(ctx, src)
			_ = src.Close(ctx)
			if err != nil {
				slog.Warn("cannot read the Source's schema", "pkg", "schema", "database", db, "err", err)
				continue
			}
			if sum != seen[db] {
				slog.Warn("the Source's schema has changed; restart VDB to copy it (this discards VDB's changes)", "pkg", "schema", "database", db)
				seen[db] = sum
			}
		}
	})
}
