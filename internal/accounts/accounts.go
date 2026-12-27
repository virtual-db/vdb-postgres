// Package accounts keeps VDB's roles, memberships and grants like the Source's.
// PostgreSQL enforces them. No password is read or stored: the Source checks
// every login.
package accounts

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/virtual-db/vdb-postgres/internal/postgres"
)

// Role is a Source role.
type Role struct {
	Name                                             string
	Super, Inherit, CreateRole, CreateDB, Login, RLS bool
	Limit                                            int
	Until                                            string
}

// Member is one membership.
type Member struct {
	Role, Member          string
	Admin, Inherit, SetOK bool
}

// Roles is what one look at the Source found.
type Roles struct {
	Roles   []Role // the oldest first
	Members []Member
}

// reserved says that VDB never takes a role from the Source under this name.
func reserved(name string) bool {
	return name == postgres.Admin || strings.HasPrefix(name, "pg_")
}

// refused are the predefined roles that reach the server's files and programs.
var refused = map[string]bool{
	"pg_read_server_files": true, "pg_write_server_files": true, "pg_execute_server_program": true,
	"pg_create_subscription": true, "pg_checkpoint": true, "pg_use_reserved_connections": true,
}

// Read looks at the Source's roles.
func Read(ctx context.Context, src *pgx.Conn) (Roles, error) {
	var out Roles
	rows, err := src.Query(ctx, `SELECT rolname, rolsuper, rolinherit, rolcreaterole, rolcreatedb, rolcanlogin, rolbypassrls,
		rolconnlimit, coalesce(rolvaliduntil::text, '') FROM pg_roles ORDER BY oid`)
	if err != nil {
		return out, err
	}
	if out.Roles, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Role]); err != nil {
		return out, err
	}
	out.Roles = slices.DeleteFunc(out.Roles, func(r Role) bool { return reserved(r.Name) })
	rows, err = src.Query(ctx, `SELECT r.rolname, u.rolname, m.admin_option, m.inherit_option, m.set_option FROM pg_auth_members m
		JOIN pg_roles r ON r.oid = m.roleid JOIN pg_roles u ON u.oid = m.member ORDER BY 1, 2, 3, 4, 5`)
	if err != nil {
		return out, err
	}
	if out.Members, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Member]); err != nil {
		return out, err
	}
	out.Members = slices.DeleteFunc(out.Members, func(m Member) bool {
		return reserved(m.Member) || m.Role == postgres.Admin || refused[m.Role]
	})
	return out, nil
}

func ident(s string) string { return pgx.Identifier{s}.Sanitize() }

func attributes(r Role) string {
	flag := func(on bool, name string) string {
		if on {
			return " " + name
		}
		return " NO" + name
	}
	until := r.Until
	if until == "" {
		until = "infinity"
	}
	// A Source superuser is never a superuser here: that would reach the
	// server's files and programs.
	return " NOSUPERUSER NOREPLICATION" + flag(r.Inherit || r.Super, "INHERIT") + flag(r.CreateRole || r.Super, "CREATEROLE") +
		flag(r.CreateDB || r.Super, "CREATEDB") + flag(r.Login, "LOGIN") + flag(r.RLS || r.Super, "BYPASSRLS") +
		fmt.Sprintf(" CONNECTION LIMIT %d VALID UNTIL '%s'", r.Limit, strings.ReplaceAll(until, "'", "''"))
}

// grants are the memberships VDB makes: the Source's, and what stands in for
// being a superuser.
func grants(r Roles) []Member {
	out := slices.Clone(r.Members)
	var supers []string
	for _, x := range r.Roles {
		if x.Super {
			supers = append(supers, x.Name)
		}
	}
	for i, s := range supers {
		for _, p := range []string{"pg_read_all_data", "pg_write_all_data", "pg_maintain", "pg_monitor", "pg_signal_backend"} {
			out = append(out, Member{Role: p, Member: s, Inherit: true, SetOK: true})
		}
		// Every role that can own something, and the first superuser, which
		// owns what the others made.
		for _, x := range r.Roles {
			if !x.Super || i > 0 && x.Name == supers[0] {
				out = append(out, Member{Role: x.Name, Member: s, Inherit: true, SetOK: true})
			}
		}
	}
	return out
}

// Changes are the statements that turn VDB from what was into what is. A role
// or membership a client made in VDB is left alone.
func Changes(was, is Roles) []string {
	var out []string
	old := map[string]Role{}
	for _, r := range was.Roles {
		old[r.Name] = r
	}
	for _, r := range is.Roles {
		o, known := old[r.Name]
		delete(old, r.Name)
		if !known {
			out = append(out, "CREATE ROLE "+ident(r.Name))
		}
		if !known || o != r {
			out = append(out, "ALTER ROLE "+ident(r.Name)+attributes(r))
		}
	}
	for _, r := range was.Roles { // gone from the Source: it may own things, so it stays
		if _, gone := old[r.Name]; gone {
			out = append(out, "ALTER ROLE "+ident(r.Name)+" NOLOGIN")
		}
	}
	before, now := grants(was), grants(is)
	for _, m := range before {
		if !slices.Contains(now, m) {
			out = append(out, "REVOKE "+ident(m.Role)+" FROM "+ident(m.Member))
		}
	}
	for _, m := range now {
		if !slices.Contains(before, m) {
			out = append(out, fmt.Sprintf("GRANT %s TO %s WITH ADMIN %t, INHERIT %t, SET %t", ident(m.Role), ident(m.Member), m.Admin, m.Inherit, m.SetOK))
		}
	}
	return out
}

// Apply runs statements one by one; one that fails is logged and left out.
func Apply(ctx context.Context, vdb *pgx.Conn, statements []string) {
	for _, q := range statements {
		if _, err := vdb.Exec(ctx, q); err != nil {
			slog.Warn("not copied", "pkg", "accounts", "statement", q, "err", err)
		}
	}
}

// Grant is one privilege on one object.
type Grant struct {
	Kind, Object, Column, Grantee, Privilege string
	Option                                   bool
}

const grantsSQL = `SELECT k.kind, k.object, k.col, coalesce(r.rolname, ''), a.privilege_type, a.is_grantable FROM (
	SELECT 'TABLE' AS kind, c.oid::regclass::text AS object, '' AS col, coalesce(c.relacl, acldefault('r', c.relowner)) AS acl
		FROM pg_class c WHERE c.relkind IN ('r', 'p', 'v', 'm', 'f') AND c.oid >= 16384
	UNION ALL SELECT 'SEQUENCE', c.oid::regclass::text, '', coalesce(c.relacl, acldefault('s', c.relowner)) FROM pg_class c WHERE c.relkind = 'S' AND c.oid >= 16384
	UNION ALL SELECT 'TABLE', a.attrelid::regclass::text, quote_ident(a.attname), a.attacl FROM pg_attribute a WHERE a.attrelid >= 16384 AND a.attacl IS NOT NULL
	UNION ALL SELECT 'SCHEMA', quote_ident(nspname), '', coalesce(nspacl, acldefault('n', nspowner)) FROM pg_namespace WHERE nspname !~ '^pg_' AND nspname <> 'information_schema'
	UNION ALL SELECT 'ROUTINE', oid::regprocedure::text, '', coalesce(proacl, acldefault('f', proowner)) FROM pg_proc WHERE oid >= 16384
	) k CROSS JOIN LATERAL aclexplode(k.acl) a LEFT JOIN pg_roles r ON r.oid = a.grantee`

// ReadGrants looks at the privileges on the objects of one Source database.
func ReadGrants(ctx context.Context, src *pgx.Conn) ([]Grant, error) {
	rows, err := src.Query(ctx, grantsSQL)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[Grant])
}

// GrantChanges are the statements for what changed on the Source. The schema
// copy made the grants there were at the start.
func GrantChanges(was, is []Grant) []string {
	statement := func(g Grant, verb, way, option string) string {
		to := "PUBLIC"
		if g.Grantee != "" {
			to = ident(g.Grantee)
		}
		what := g.Privilege
		if g.Column != "" {
			what += " (" + g.Column + ")"
		}
		return verb + " " + what + " ON " + g.Kind + " " + g.Object + " " + way + " " + to + option
	}
	had, has := map[Grant]bool{}, map[Grant]bool{}
	for _, g := range was {
		had[g] = true
	}
	for _, g := range is {
		has[g] = true
	}
	var out []string
	for _, g := range was {
		if !has[g] {
			out = append(out, statement(g, "REVOKE", "FROM", ""))
		}
	}
	for _, g := range is {
		if !had[g] {
			option := ""
			if g.Option {
				option = " WITH GRANT OPTION"
			}
			out = append(out, statement(g, "GRANT", "TO", option))
		}
	}
	return out
}
