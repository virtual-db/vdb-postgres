package accounts

import (
	"slices"
	"strings"
	"testing"
)

func TestASourceSuperuserIsNoSuperuserHere(t *testing.T) {
	is := Roles{Roles: []Role{{Name: "postgres", Super: true, Login: true}, {Name: "app", Login: true}, {Name: "dba", Super: true}}}
	all := strings.Join(Changes(Roles{}, is), "\n")
	if strings.Contains(all, " SUPERUSER") {
		t.Fatal(all)
	}
	for _, want := range []string{`ALTER ROLE "dba" NOSUPERUSER`, `GRANT "app" TO "postgres"`, `GRANT "app" TO "dba"`, `GRANT "postgres" TO "dba"`, "BYPASSRLS"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %s in\n%s", want, all)
		}
	}
	if strings.Contains(all, `GRANT "dba" TO "postgres"`) {
		t.Error("memberships in a circle")
	}
}

func TestOnlyWhatChangedOnTheSourceIsApplied(t *testing.T) {
	was := Roles{Roles: []Role{{Name: "a", Login: true}, {Name: "b", Login: true}}, Members: []Member{{Role: "a", Member: "b"}}}
	if got := Changes(was, was); len(got) != 0 {
		t.Fatal(got)
	}
	got := Changes(was, Roles{Roles: []Role{{Name: "a", Login: true}}})
	want := []string{`ALTER ROLE "b" NOLOGIN`, `REVOKE "a" FROM "b"`}
	if !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

func TestGrantChanges(t *testing.T) {
	old := []Grant{{Kind: "TABLE", Object: "public.t", Grantee: "a", Privilege: "SELECT"}, {Kind: "ROUTINE", Object: "f()", Privilege: "EXECUTE"}}
	now := []Grant{old[0], {Kind: "TABLE", Object: "public.t", Column: "c", Grantee: "a", Privilege: "UPDATE", Option: true}}
	want := []string{`REVOKE EXECUTE ON ROUTINE f() FROM PUBLIC`, `GRANT UPDATE (c) ON TABLE public.t TO "a" WITH GRANT OPTION`}
	if got := GrantChanges(old, now); !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}
