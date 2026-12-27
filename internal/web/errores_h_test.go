package web_test

// Una lectura que falla no puede salir como «no hay nada»: cada caso rompe en la base lo que lee una página y la vuelve a pedir.

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"jighub/internal/store"
)

func TestLoQueNoSeLeeSeDice(t *testing.T) {
	const (
		sinProyectos = `ALTER VIEW team_reach RENAME TO team_reach_fuera`
		bloqueos     = `ALTER TABLE project_blocks RENAME COLUMN reason TO reason_fuera`
	)
	version := func(t *testing.T, e *env) {
		e.sql(t, `INSERT INTO releases (project_id, tag, tx, title, state, created_by, created_by_id, published_at)
			SELECT id, 'v1.0', 1, 'Primera', 'published', 'ana', $1, now() FROM projects WHERE slug = 'jig'`, mustUser(t, e, "ana").ID)
	}
	for _, c := range []struct {
		name, path, rompe string
		antes             func(*testing.T, *env)
		code              int
		dice              string
		calla             []string // lo que no puede salir sin haber leído
	}{
		{name: "ajustes de propuestas", path: "/equipo/jig/propuestas", rompe: `ALTER TABLE proposal_settings RENAME TO proposal_settings_fuera`,
			code: 200, dice: "No pudimos leer los ajustes de las propuestas", calla: []string{`name="seccion" value="unir"`, `name="seccion" value="recordar"`, `name="activo"`}},
		{name: "fijados del perfil", path: "/ajustes/perfil", rompe: `ALTER TABLE profile_pins RENAME TO profile_pins_fuera`,
			code: 200, dice: "No pudimos leer el estado, los enlaces", calla: []string{`name="estado"`, `name="readme"`}},
		{name: "enlaces del perfil", path: "/ajustes/perfil", rompe: `ALTER TABLE profile_links RENAME TO profile_links_fuera`,
			code: 200, dice: "No pudimos leer el estado, los enlaces", calla: []string{`name="enlace_url"`}},
		{name: "fijados de la organización", path: "/orgs/equipo/presentacion", rompe: `ALTER TABLE profile_pins RENAME TO profile_pins_fuera`,
			code: 200, dice: "No pudimos leer el estado, los enlaces", calla: []string{`name="readme"`}},
		{name: "origen de las discusiones", path: "/orgs/equipo/presentacion", rompe: `ALTER TABLE org_discussions RENAME TO org_discussions_fuera`,
			code: 200, calla: []string{`action="/orgs/equipo/presentacion/discusiones"`}},
		{name: "proyectos de un token", path: "/ajustes/tokens", rompe: sinProyectos, code: 500},
		{name: "bloqueados", path: "/equipo/jig/moderacion", rompe: bloqueos, code: 500, dice: "No pudimos leer quién está bloqueado"},
		{name: "apelaciones", path: "/equipo/jig/moderacion", rompe: `ALTER TABLE takedowns RENAME TO takedowns_fuera`,
			code: 200, dice: "No pudimos leer las apelaciones"},
		{name: "actividad de la cuenta", path: "/ajustes/seguridad", rompe: `ALTER TABLE audit_events RENAME TO audit_events_fuera`,
			code: 200, dice: "No pudimos leer la actividad reciente"},
		{name: "archivos de una versión", path: "/equipo/jig/versiones/v1.0", antes: version, rompe: `ALTER TABLE release_assets RENAME TO release_assets_fuera`,
			code: 200, dice: "No pudimos leer los archivos de esta versión"},
		{name: "invitaciones de la organización", path: "/orgs/equipo/miembros", rompe: `ALTER TABLE org_member_invites RENAME TO org_member_invites_fuera`,
			code: 200, dice: "No pudimos leer las invitaciones pendientes"},
		{name: "enlaces de la organización", path: "/orgs/equipo/miembros", rompe: `ALTER TABLE org_invitations RENAME TO org_invitations_fuera`,
			code: 200, dice: "No pudimos leer los enlaces de invitación"},
		{name: "invitaciones del proyecto", path: "/equipo/jig/ajustes/acceso", rompe: `ALTER TABLE org_member_invites RENAME TO org_member_invites_fuera`,
			code: 200, dice: "No pudimos leer las invitaciones pendientes"},
		{name: "enlaces del proyecto", path: "/equipo/jig/ajustes/acceso", rompe: `ALTER TABLE org_invitations RENAME TO org_invitations_fuera`,
			code: 200, dice: "No pudimos leer los enlaces de invitación"},
		{name: "discusiones de la organización", path: "/orgs/equipo/todas-las-discusiones", rompe: sinProyectos, code: 500, dice: "No pudimos leer las discusiones"},
		{name: "hitos de la organización", path: "/orgs/equipo/hitos", rompe: sinProyectos, code: 500, dice: "No pudimos leer los hitos"},
		{name: "lo que se pierde al borrar", path: "/equipo/jig/ajustes/avanzado", rompe: `ALTER TABLE trunk_index RENAME TO trunk_index_fuera`,
			code: 500, dice: "No pudimos leer qué se perdería"},
		{name: "inicio sin propuestas", path: "/", rompe: `ALTER TABLE proposals RENAME TO proposals_fuera`,
			code: 200, dice: "No pudimos leer parte de esta página", calla: []string{"Todavía no ha entrado nada"}},
		{name: "inicio sin proyectos", path: "/", rompe: sinProyectos,
			code: 200, dice: "No pudimos leerlo todo.", calla: []string{"Va bien.", "Todavía no ha entrado nada"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newEnv(t)
			e.login(t)
			if c.antes != nil {
				c.antes(t, e)
			}
			sano := expect(t, e.get(t, c.path), http.StatusOK)
			if c.dice != "" && strings.Contains(sano, c.dice) {
				t.Fatalf("el aviso sale sin fallo: %q", c.dice)
			}
			for _, no := range c.calla { // si nunca sale, comprobar que falta no dice nada
				if !strings.Contains(sano, no) {
					t.Fatalf("sin fallo debería salir %q", no)
				}
			}
			e.sql(t, c.rompe)
			b := expect(t, e.get(t, c.path), c.code)
			if !strings.Contains(b, c.dice) {
				t.Errorf("no dice %q: %.600s", c.dice, b)
			}
			for _, no := range c.calla {
				if strings.Contains(b, no) {
					t.Errorf("sin haber leído no puede salir %q", no)
				}
			}
		})
	}
}

func TestAutorizarSinLaListaDeProyectos(t *testing.T) {
	e, req := oauthSetup(t)
	expect(t, e.get(t, "/oauth/authorize?"+req.Encode()), http.StatusOK)
	e.sql(t, `ALTER VIEW team_reach RENAME TO team_reach_fuera`)
	expect(t, e.get(t, "/oauth/authorize?"+req.Encode()), http.StatusInternalServerError, "No pudimos leer tus proyectos")
}

// Si no se puede leer qué ve la persona, la semana no se da por resumida: sale en la pasada siguiente.
func TestResumenDeSeguidosSeReintentaSinProyectos(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	ana := mustUser(t, e, "ana")
	org, _ := e.q.GetOrgBySlug(ctx, "equipo")
	p, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	robot, err := e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "robot", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.sql(t, `UPDATE users SET agent_public = true WHERE id = $1`, robot.ID)
	if err := e.q.FollowUser(ctx, store.FollowUserParams{FollowerID: ana.ID, FolloweeUserID: &robot.ID}); err != nil {
		t.Fatal(err)
	}
	landAt(t, e, p, 11, "robot", "ana", "migrar", 2*time.Hour)
	now := time.Now()
	e.sql(t, `ALTER VIEW team_reach RENAME TO team_reach_fuera`)
	if n, err := e.srv.FollowDigestsForTest(ctx, now); err != nil || n != 0 {
		t.Fatalf("sin poder leer: %d %v", n, err)
	}
	e.sql(t, `ALTER VIEW team_reach_fuera RENAME TO team_reach`)
	if n, err := e.srv.FollowDigestsForTest(ctx, now); err != nil || n != 1 {
		t.Fatalf("la pasada siguiente: %d %v", n, err)
	}
}
