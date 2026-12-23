package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/hechos"
	"jighub/internal/store"
)

// El Enjambre enseña a los miembros lo hecho con el proyecto; sin sesión no sale.
func TestElEnjambreEnsenaLoHechoFueraDelCodigo(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	ctx := context.Background()
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	ana, err := e.q.GetUserByHandleLower(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	hechos.Anotar(ctx, e.q, p, hechos.SiteEnabled, authz.ActorOf(ana), nil)
	b := body(e.get(t, "/equipo/jig/enjambre"))
	for _, want := range []string{"Hecho fuera del código", "Se encendió el sitio web", "@ana"} {
		if !strings.Contains(b, want) {
			t.Errorf("falta %q", want)
		}
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = nil
	if b := body(e.get(t, "/equipo/jig/enjambre")); strings.Contains(b, "Se encendió el sitio web") {
		t.Error("el anónimo no debe ver lo hecho con el proyecto")
	}
}

// Actividad global cuenta lo hecho fuera del código de lo que se sigue u observa, y solo a los miembros del proyecto.
func TestActividadGlobalConLoHechoFueraDelCodigo(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t) // ana, dueña
	ana := mustUser(t, e, "ana")
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	robot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE users SET agent_public = true WHERE id = $1`, robot.ID); err != nil {
		t.Fatal(err)
	}
	beto, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "beto", DisplayName: "Beto"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{ana.ID, beto.ID} {
		if err := e.q.FollowUser(ctx, store.FollowUserParams{FollowerID: id, FolloweeUserID: &robot.ID}); err != nil {
			t.Fatal(err)
		}
	}
	hechos.Anotar(ctx, e.q, p, hechos.SiteEnabled, authz.ActorOf(robot), nil)
	hechos.Anotar(ctx, e.q, p, hechos.Archived, authz.ActorOf(ana), nil)

	// Por seguir al agente sale lo suyo, con quién responde; lo de ana, que no sigue, no.
	b := expect(t, e.get(t, "/actividad"), 200, "Se encendió el sitio web", "robot", "responde @ana")
	if strings.Contains(b, "Se archivó el proyecto") {
		t.Error("lo de una cuenta que no sigue solo sale si observa el proyecto")
	}
	if b := expect(t, e.get(t, "/actividad?tipo=persona"), 200); strings.Contains(b, "Se encendió el sitio web") {
		t.Error("tipo=persona no trae lo de un agente")
	}
	expect(t, e.cpost(t, "/equipo/jig/observar", url.Values{"nivel": {"todo"}}), 303)
	expect(t, e.get(t, "/actividad"), 200, "Se encendió el sitio web", "Se archivó el proyecto")
	if b := expect(t, e.get(t, "/actividad?quien=robot"), 200, "Se encendió el sitio web"); strings.Contains(b, "Se archivó el proyecto") {
		t.Error("quien=robot deja solo lo del agente")
	}

	// Sin acceso no se ve nada; con el proyecto público tampoco, porque no es miembro.
	e.sessionFor(t, beto.ID)
	nothing := func(when string) {
		t.Helper()
		b := expect(t, e.get(t, "/actividad"), 200)
		for _, secret := range []string{"Se encendió el sitio web", "Se archivó el proyecto", "responde @ana"} {
			if strings.Contains(b, secret) {
				t.Errorf("%s: beto no debe ver %q", when, secret)
			}
		}
	}
	nothing("proyecto privado")
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	nothing("proyecto público")
	// Como miembro, sí.
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: beto.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	expect(t, e.get(t, "/actividad"), 200, "Se encendió el sitio web")
}
