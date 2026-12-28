package web_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

type dejado struct {
	*env
	t        *testing.T
	proj     store.Project
	ana, bea store.User
	robot    store.User // agente de bea
}

func newDejado(t *testing.T) *dejado {
	t.Helper()
	e := newEnv(t)
	e.login(t)
	ctx := t.Context()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	d := &dejado{env: e, t: t, ana: mustUser(t, e, "ana")}
	if d.proj, err = e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"}); err != nil {
		t.Fatal(err)
	}
	if d.bea, err = e.q.CreateUser(ctx, store.CreateUserParams{Handle: "bea", DisplayName: "Bea"}); err != nil {
		t.Fatal(err)
	}
	if d.robot, err = e.q.CreateAgent(ctx, store.CreateAgentParams{Handle: "robot", DisplayName: "Robot", ResponsibleUserID: &d.bea.ID}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{d.bea.ID, d.robot.ID} {
		if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: id, Role: "reader"}); err != nil {
			t.Fatal(err)
		}
	}
	d.rol(d.bea.ID, "contributor")
	return d
}

func (d *dejado) rol(user uuid.UUID, role string) {
	d.t.Helper()
	if err := d.q.SetProjectUserRole(d.t.Context(), store.SetProjectUserRoleParams{OrgID: d.proj.OrgID, ProjectID: d.proj.ID, UserID: &user, Role: role}); err != nil {
		d.t.Fatal(err)
	}
}

// hook apunta un webhook y devuelve su dirección en la web.
func (d *dejado) hook(name string, by uuid.UUID, ofProject bool) string {
	d.t.Helper()
	var project *uuid.UUID
	base := "/orgs/equipo/webhooks/"
	if ofProject {
		project, base = &d.proj.ID, "/equipo/jig/ajustes/webhooks/"
	}
	id := uuid.New()
	d.sql(d.t, `INSERT INTO webhooks (id, org_id, project_id, name, url, secret_sealed, created_by) VALUES ($1, $2, $3, $4, 'https://ejemplo.test/a', 'x', $5)`,
		id, d.proj.OrgID, project, name, by)
	return base + id.String()
}

func (d *dejado) pagina(u store.User, path string) string {
	d.t.Helper()
	d.sessionFor(d.t, u.ID)
	return expect(d.t, d.get(d.t, path), 200)
}

// detalle es lo que lleva la pregunta del botón: el contenido de su <template>.
func detalle(t *testing.T, page string, id uuid.UUID) string {
	t.Helper()
	_, after, ok := strings.Cut(page, `<template id="dejado-`+id.String()+`">`)
	if !ok || !strings.Contains(page, `data-detalle="dejado-`+id.String()+`"`) {
		t.Fatalf("la pregunta no lleva nada: %s", id)
	}
	in, _, _ := strings.Cut(after, "</template>")
	return in
}

func TestQuitarAAlguienListaLoQueDeja(t *testing.T) {
	d := newDejado(t)
	proyecto := d.hook("de-bea", d.bea.ID, true)
	organizacion := d.hook("de-bea-org", d.bea.ID, false)
	delAgente := d.hook("de-su-agente", d.robot.ID, true)
	ajeno := d.hook("de-ana", d.ana.ID, true)
	d.sql(t, `INSERT INTO task_secrets (project_id, name, sealed, updated_by) VALUES ($1, 'CLAVE_DE_BEA', 'x', $2)`, d.proj.ID, d.bea.ID)
	d.sql(t, `INSERT INTO users (handle, display_name, kind, responsible_org_id) VALUES ('comun', 'Común', 'agent', $1)`, d.proj.OrgID)
	d.sql(t, `INSERT INTO api_tokens (user_id, name, prefix, token_hash, permissions, project_ids, created_by, expires_at)
		SELECT id, 'despliegue', 'jh_x', 'h', ARRAY['project.read'], ARRAY[$1::uuid], $2, now() + interval '1 day' FROM users WHERE handle = 'comun'`, d.proj.ID, d.bea.ID)

	t.Run("de la organización", func(t *testing.T) {
		got := detalle(t, d.pagina(d.ana, "/orgs/equipo/miembros"), d.bea.ID)
		for _, want := range []string{proyecto, organizacion, delAgente, "/equipo/jig/tareas/secretos", "CLAVE_DE_BEA", "@bea"} {
			if !strings.Contains(got, want) {
				t.Errorf("falta %s en %s", want, got)
			}
		}
		// Lo de otra persona no; y ese token se revoca al salir.
		unseen(t, got, ajeno, "despliegue")
	})

	var row uuid.UUID
	if err := d.pl.QueryRow(t.Context(), `SELECT id FROM project_roles WHERE user_id = $1`, d.bea.ID).Scan(&row); err != nil {
		t.Fatal(err)
	}
	t.Run("de un proyecto", func(t *testing.T) {
		got := detalle(t, d.pagina(d.ana, "/equipo/jig/ajustes/acceso"), row)
		for _, want := range []string{proyecto, delAgente, "CLAVE_DE_BEA", "despliegue", "/orgs/equipo/agentes/comun"} {
			if !strings.Contains(got, want) {
				t.Errorf("falta %s en %s", want, got)
			}
		}
		unseen(t, got, organizacion, ajeno)
	})

	// Quien administra el proyecto sin administrar la organización no ve lo que no puede abrir.
	t.Run("sin ver los agentes de la organización", func(t *testing.T) {
		eva, err := d.q.CreateUser(t.Context(), store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
		if err != nil {
			t.Fatal(err)
		}
		if err := d.q.AddOrgMember(t.Context(), store.AddOrgMemberParams{OrgID: d.proj.OrgID, UserID: eva.ID, Role: "reader"}); err != nil {
			t.Fatal(err)
		}
		d.rol(eva.ID, "owner")
		page := d.pagina(eva, "/equipo/jig/ajustes/acceso")
		if got := detalle(t, page, row); !strings.Contains(got, proyecto) {
			t.Errorf("falta lo del proyecto: %s", got)
		}
		unseen(t, page, "despliegue", "/orgs/equipo/agentes/comun", organizacion)
		// Y quien no quita a nadie no recibe nada.
		unseen(t, d.pagina(eva, "/orgs/equipo/miembros"), "data-detalle", proyecto, organizacion)
	})

	if n := d.cuenta(t, `SELECT count(*) FROM webhooks WHERE active`); n != 4 {
		t.Errorf("listar apagó webhooks: quedan %d", n)
	}
}

func TestExternoListaLoQueDeja(t *testing.T) {
	d := newDejado(t)
	d.sql(t, `DELETE FROM org_members WHERE user_id = $1`, d.bea.ID)
	proyecto := d.hook("de-bea", d.bea.ID, true)
	var row uuid.UUID
	if err := d.pl.QueryRow(t.Context(), `SELECT id FROM project_roles WHERE user_id = $1`, d.bea.ID).Scan(&row); err != nil {
		t.Fatal(err)
	}
	page := d.pagina(d.ana, "/orgs/equipo/externos")
	for _, id := range []uuid.UUID{d.bea.ID, row} {
		if got := detalle(t, page, id); !strings.Contains(got, proyecto) {
			t.Errorf("falta %s en %s", proyecto, got)
		}
	}
}

func TestAgenteDesactivadoDiceQueDeja(t *testing.T) {
	d := newDejado(t)
	proyecto := d.hook("del-robot", d.robot.ID, true)
	parado := d.hook("parado", d.robot.ID, true)
	d.sql(t, `UPDATE webhooks SET paused_at = now() WHERE name = 'parado'`)
	limitado := d.hook("limitado", d.robot.ID, false)
	d.sql(t, `UPDATE webhooks SET agent_authors = ARRAY[created_by] WHERE name = 'limitado'`)
	libre := d.hook("libre", d.robot.ID, false) // lo reescribió una persona: sigue enviando
	ajeno := d.hook("de-ana", d.ana.ID, true)
	const page = "/ajustes/agentes/robot"

	d.sql(t, `UPDATE users SET is_instance_admin = true WHERE id = $1`, d.ana.ID)
	unseen(t, d.pagina(d.bea, page), "dejado-t")
	d.sessionFor(t, d.bea.ID)
	expect(t, d.postForm(t, page+"/estado", url.Values{"estado": {"desactivar"}}), 303)

	// Responde por él, pero no puede ver esos webhooks: ni enlaces ni cuántos son.
	unseen(t, d.pagina(d.bea, page), "dejado-t", "que sigue enviando", "que siguen enviando", proyecto, libre)

	d.rol(d.bea.ID, "maintainer")
	got := d.pagina(d.bea, page)
	if !strings.Contains(got, "Creó 1 webhook que sigue enviando") || !strings.Contains(got, proyecto) {
		t.Errorf("no dice lo que deja en el proyecto")
	}
	unseen(t, got, parado, limitado, libre, ajeno)

	d.sql(t, `UPDATE org_members SET role = 'owner' WHERE user_id = $1`, d.bea.ID)
	got = d.pagina(d.bea, page)
	if !strings.Contains(got, "Creó 2 webhooks que siguen enviando") || !strings.Contains(got, libre) {
		t.Errorf("no cuenta el de la organización que sigue enviando")
	}
	unseen(t, got, parado, limitado, ajeno)
}

func TestCortarCredencialesNoSaleDesactivado(t *testing.T) {
	d := newDejado(t)
	const page = "/ajustes/agentes/robot"
	got := d.pagina(d.bea, page)
	for _, want := range []string{`id="cortar-t"`, "No activa, desactiva ni cambia los accesos del agente: para que vuelva a entrar hay que crearle credenciales nuevas."} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %s", want)
		}
	}
	unseen(t, got, "No desactiva al agente")
	expect(t, d.postForm(t, page+"/estado", url.Values{"estado": {"desactivar"}}), 303)
	unseen(t, d.pagina(d.bea, page), `id="cortar-t"`)
}

func TestAvisosConCorreoMalGuardaLoDemas(t *testing.T) {
	d := newDejado(t)
	d.sql(t, `INSERT INTO notification_prefs (user_id, email, digest) VALUES ($1, 'ana@ejemplo.test', 'dia')`, d.ana.ID)
	d.sessionFor(t, d.ana.ID)
	w := d.postForm(t, "/ajustes/avisos", url.Values{"email": {"no es un correo"}, "resumen": {"hora"}, "inmediato": {"on"}})
	expect(t, d.getAfter(t, "/ajustes/avisos", w), 200, "Se guardó todo menos el correo: no parece válido.")
	if n := d.cuenta(t, `SELECT count(*) FROM notification_prefs WHERE user_id = $1 AND email = 'ana@ejemplo.test' AND digest = 'hora' AND email_immediate`, d.ana.ID); n != 1 {
		t.Fatal("no se guardó lo demás, o cambió la dirección")
	}
}
