package tokens_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// Pedir una verificación es de quien mantiene el proyecto y puede escribir en él; leer su resultado va en `read`.
func TestQuienPuedePedirUnaVerificacion(t *testing.T) {
	x := newXEnv(t)
	const want = "project:cerrado:verify_now"
	all := []authz.Action{authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings}
	check := func(when string, perms []authz.Action, given bool) {
		t.Helper()
		resp, oe := x.exchange(x.pat(t, x.person, x.person, perms), nil)
		if oe != nil {
			t.Fatalf("%s: %v", when, oe)
		}
		got := strings.Fields(x.verify(t, resp.AccessToken).Scope)
		if slices.Contains(got, want) != given {
			t.Errorf("%s: %v", when, got)
		}
		if slices.Contains(got, "all:verify_now") || slices.Contains(got, "project:cerrado:admin") {
			t.Errorf("%s, de más: %v", when, got)
		}
	}
	check("contribuye", all, false)
	if err := x.q.SetProjectUserRole(context.Background(), store.SetProjectUserRoleParams{OrgID: x.org.ID, ProjectID: x.priv.ID, UserID: &x.person.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	check("mantiene", all, true)
	check("mantiene, con un token que no entra cambios", []authz.Action{authz.ProjectRead, authz.ProjectSettings}, false)
	check("mantiene, con un token sin ajustes", []authz.Action{authz.ProjectRead, authz.ProjectLand}, false)

	x.ex.Frenos = []tokens.Freno{func(context.Context, authz.Actor, store.Project, time.Time) (*tokens.Veto, error) {
		return &tokens.Veto{Motivo: "cerrado"}, nil
	}}
	check("con la entrada cerrada", all, false)
	x.ex.Frenos = nil
	if _, err := x.pool.Exec(context.Background(), "UPDATE projects SET archived_at = now() WHERE id = $1", x.priv.ID); err != nil {
		t.Fatal(err)
	}
	check("archivado", all, false)
}

// Si el token no cabe, antes de dejar un proyecto fuera se quita poder pedir verificaciones.
func TestPedirVerificacionesNoDejaProyectosFuera(t *testing.T) {
	x := newXEnv(t)
	ctx := context.Background()
	if err := x.q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: x.org.ID, UserID: x.person.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	const n = 50
	for i := range n {
		slug := fmt.Sprintf("proyecto-de-nombre-largo-%03d", i)
		if _, err := x.q.CreateProject(ctx, store.CreateProjectParams{OrgID: x.org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "private"}); err != nil {
			t.Fatal(err)
		}
	}
	raw := x.pat(t, x.person, x.person, []authz.Action{authz.ProjectRead, authz.ProjectLand, authz.ProjectSettings})
	resp, oe := x.exchange(raw, nil)
	if oe != nil {
		t.Fatal(oe)
	}
	got := x.verify(t, resp.AccessToken).Scope
	if len(resp.AccessToken) > tokens.MaxTokenBytes || strings.Count(got, "project:proyecto-de-nombre-largo-") != 2*n || strings.Contains(got, ":verify_now") {
		t.Fatalf("%d bytes: %s", len(resp.AccessToken), got)
	}
	// Pedido por su nombre, sí va.
	one, oe := x.exchange(raw, func(r *tokens.ExchangeRequest) { r.Scope = "project:cerrado:verify_now" })
	if oe != nil || one.Scope != "project:cerrado:verify_now" {
		t.Fatalf("por su nombre: %q %v", one.Scope, oe)
	}
}
