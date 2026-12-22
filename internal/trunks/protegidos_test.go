package trunks_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

func TestParsePatterns(t *testing.T) {
	got, err := trunks.ParsePatterns([]string{" V* ", "@produccion", "", "v*", "*-final"})
	if err != nil || !slices.Equal(got, []string{"*-final", "produccion", "v*"}) {
		t.Fatalf("patrones: %v %v", got, err)
	}
	for _, bad := range []string{"v?", "v[0-9]", "1.*", "a/b", `v\*`, strings.Repeat("a", 65)} {
		if _, err := trunks.ParsePatterns([]string{bad}); err == nil {
			t.Errorf("%q no debería servir", bad)
		}
	}
	many := make([]string, trunks.MaxProtected+1)
	for i := range many {
		many[i] = "a" + strings.Repeat("x", i)
	}
	if _, err := trunks.ParsePatterns(many); err == nil {
		t.Error("pasó el tope")
	}
	if p, ok := trunks.ProtectedBy(got, "V1.0"); !ok || p != "v*" {
		t.Errorf("V1.0: %q %v", p, ok)
	}
	if _, ok := trunks.ProtectedBy(got, "estable"); ok {
		t.Error("estable no está protegido")
	}
}

// Solo quien mantiene crea, mueve o borra un nombre protegido, también al publicar una versión (EnsureFixedTag).
func TestProtectedMarkers(t *testing.T) {
	pool := dbtest.Pool(t)
	q := store.New(pool)
	ctx := context.Background()
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, err := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	account := func(handle string, role authz.Role) trunks.Actor {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: string(role)}); err != nil {
			t.Fatal(err)
		}
		return trunks.Actor{Kind: "user", ID: &u.ID, Name: handle, ResponsibleID: &u.ID}
	}
	maint, contrib := account("marta", authz.RoleMaintainer), account("mario", authz.RoleContributor)
	f := &fakeJig{}
	s := trunks.New(q, f)
	if _, err := s.SaveProtected(ctx, p, maint, []string{"v*", "produccion"}); err != nil {
		t.Fatal(err)
	}

	forbidden := func(what string, err error) {
		t.Helper()
		var te *trunks.Error
		if !errors.As(err, &te) || te.Code != "Forbidden" {
			t.Errorf("%s: %v", what, err)
		}
	}
	forbidden("crear", s.CreateMarker(ctx, p, contrib, "v1", "fixed", 3, "x"))
	forbidden("publicar", s.EnsureFixedTag(ctx, p, contrib, "v1", 3, "Versión v1"))
	if err := s.CreateMarker(ctx, p, maint, "produccion", "moving", 3, "x"); err != nil {
		t.Fatal(err)
	}
	forbidden("mover", s.MoveMarker(ctx, p, contrib, "produccion", 4, "x"))
	forbidden("borrar", s.DeleteMarker(ctx, p, contrib, "produccion", "x"))
	if err := s.CreateMarker(ctx, p, contrib, "estable", "moving", 3, "x"); err != nil {
		t.Errorf("un nombre libre: %v", err)
	}
	if err := s.MoveMarker(ctx, p, maint, "produccion", 4, "x"); err != nil {
		t.Errorf("quien mantiene: %v", err)
	}
	// Un token de quien mantiene sin project.settings no hereda la excepción.
	u, err := q.GetUser(ctx, *maint.ID)
	if err != nil {
		t.Fatal(err)
	}
	narrow := authz.ActorOf(u)
	narrow.Token = &authz.TokenScope{Permissions: map[authz.Action]bool{authz.ProjectRead: true, authz.ProjectLand: true}}
	withToken := authz.WithActor(ctx, func() authz.Actor { return narrow })
	forbidden("token corto", s.MoveMarker(withToken, p, maint, "produccion", 5, "x"))

	// Sin patrones vuelve a ser libre.
	if _, err := s.SaveProtected(ctx, p, maint, nil); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMarker(ctx, p, contrib, "produccion", "x"); err != nil {
		t.Errorf("sin protección: %v", err)
	}
}
