package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"jighub/internal/store"
)

func jigDelAlta(t *testing.T, e *env) store.Project {
	t.Helper()
	ctx := context.Background()
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func altaForm(handle, project, role string) url.Values {
	return url.Values{"handle": {handle}, "responsable": {"yo"}, "rol": {"contributor"}, "proyecto_acceso": {project}, "rol_proyecto": {role}}
}

const rolesVivos = `SELECT count(*) FROM project_roles_live r JOIN users u ON u.id = r.user_id WHERE u.handle = $1 AND r.role = $2`

// Desde un proyecto: viene elegido, la cuenta y el acceso van en un envío, el token viene puesto para él y la página dice cómo
// conectarlo y si ya se conectó.
func TestAltaDeAgenteDesdeElProyecto(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	p := jigDelAlta(t, e)
	chosen := `value="` + p.ID.String() + `" selected`

	expect(t, e.get(t, "/ajustes/agentes?proyecto=equipo/jig"), http.StatusOK, chosen)
	notContain(t, "sin venir de un proyecto", expect(t, e.get(t, "/ajustes/agentes"), http.StatusOK, "proyecto_acceso"), chosen)

	w := e.cpost(t, "/ajustes/agentes", altaForm("alta-uno", p.ID.String(), "contributor"))
	const page = "/ajustes/agentes/alta-uno?proyecto=equipo%2Fjig"
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != page+"#conectar" {
		t.Fatalf("alta: %d %q", w.Code, w.Header().Get("Location"))
	}
	if n := e.cuenta(t, rolesVivos, "alta-uno", "contributor"); n != 1 {
		t.Fatalf("accesos: %d", n)
	}
	got := expect(t, e.get(t, page+"&permiso=project.land"), http.StatusOK, `value="principal"`,
		`value="project.read" checked`, `value="project.propose" checked`, `value="`+p.ID.String()+`" checked`,
		"claude mcp add --transport http jighub http://localhost:8080/mcp", "export JIG_AGENT=alta-uno", "jig --project "+p.JigdProject+" start", "Sin señal todavía")
	notContain(t, "antes de crear el token", got, `value="project.land" checked`, `value="project.comment" checked`, "jh_agt_")

	got = expect(t, e.cpost(t, "/ajustes/agentes/alta-uno/tokens", url.Values{"nombre": {"principal"}, "dias": {"30"},
		"permiso": {"project.read"}, "alcance": {"algunos"}, "proyecto": {p.ID.String()}}), http.StatusOK, "jh_agt_", "export JIG_AGENT=alta-uno")
	secret := got[strings.Index(got, "jh_agt_"):]
	secret = secret[:strings.IndexAny(secret, `<"`)]
	if n := strings.Count(got, secret); n != 2 { // el texto y su botón de copiar; en ninguna orden
		t.Fatalf("el token sale %d veces", n)
	}
	notContain(t, "al volver", expect(t, e.get(t, page), http.StatusOK), secret, `value="principal"`)

	e.sql(t, `UPDATE api_tokens SET last_used_at = now() WHERE user_id = $1`, mustUser(t, e, "alta-uno").ID)
	notContain(t, "ya conectado", expect(t, e.get(t, "/ajustes/agentes/alta-uno"), http.StatusOK, "Se conectó"), "Sin señal todavía")

	// En la organización, el mismo envío.
	w = e.cpost(t, "/orgs/equipo/agentes", altaForm("alta-org", p.ID.String(), "reader"))
	if w.Code != http.StatusSeeOther || !strings.HasPrefix(w.Header().Get("Location"), "/orgs/equipo/agentes/alta-org?proyecto=") {
		t.Fatalf("alta en la organización: %d %q", w.Code, w.Header().Get("Location"))
	}
	if n := e.cuenta(t, rolesVivos, "alta-org", "reader"); n != 1 {
		t.Fatalf("accesos del de la organización: %d", n)
	}
	// A un lector no se le deja puesto proponer.
	lector, _, _ := strings.Cut(w.Header().Get("Location"), "#")
	got = expect(t, e.get(t, lector), http.StatusOK, `value="project.read" checked`)
	notContain(t, "token de un lector", got, `value="project.propose" checked`, "JIG_AGENT=")
}

// Quien no puede dar ese acceso no lo da por aquí, y tampoco queda un agente a medias.
func TestAltaDeAgenteNoDaAccesoDeMas(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	p := jigDelAlta(t, e)
	agents := func() int {
		return e.cuenta(t, `SELECT count(*) FROM users WHERE kind = 'agent' AND handle LIKE 'alta-%'`)
	}
	refused := func(what, project, role string) {
		t.Helper()
		if w := e.cpost(t, "/ajustes/agentes", altaForm("alta-no", project, role)); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/ajustes/agentes" {
			t.Fatalf("%s: %d %q", what, w.Code, w.Header().Get("Location"))
		}
		if n := agents(); n != 0 {
			t.Fatalf("%s: se creó el agente", what)
		}
	}
	refused("dueño de proyecto", p.ID.String(), "owner")
	refused("sin rol", p.ID.String(), "")
	refused("proyecto que no existe", "6f1d3a2e-0000-4000-8000-000000000000", "reader")
	e.sql(t, `UPDATE projects SET archived_at = now() WHERE id = $1`, p.ID)
	refused("archivado", p.ID.String(), "reader")
	e.sql(t, `UPDATE projects SET archived_at = NULL WHERE id = $1`, p.ID)

	luis := e.addUser(t, "luis", "", false)
	e.sessionFor(t, luis.ID)
	refused("sin ver el proyecto", p.ID.String(), "reader")
	notContain(t, "un privado ajeno", expect(t, e.get(t, "/ajustes/agentes?proyecto=equipo/jig"), http.StatusOK), p.ID.String(), "equipo/jig")

	e.lectorDeJig(t, luis.ID)
	refused("lector", p.ID.String(), "reader")
	got := expect(t, e.get(t, "/ajustes/agentes?proyecto=equipo/jig"), http.StatusOK, "En equipo/jig no puedes dar acceso")
	notContain(t, "lector", got, `value="`+p.ID.String()+`" selected`)

	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: p.OrgID, ProjectID: p.ID, UserID: &luis.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	refused("por encima de su rol", p.ID.String(), "maintainer")

	// Sin proyecto se crea como siempre, sin acceso: la dirección no se lo da ni le prepara un token.
	e.cpost(t, "/ajustes/agentes", altaForm("alta-sola", "", "maintainer"))
	got = expect(t, e.get(t, "/ajustes/agentes/alta-sola?proyecto=equipo/jig&permiso=project.land"), http.StatusOK, "Darle acceso en equipo/jig")
	notContain(t, "agente sin acceso", got, `value="principal"`, `value="project.propose" checked`, `value="project.land" checked`, "jig --project")
	if n := e.cuenta(t, `SELECT count(*) FROM project_roles_live r JOIN users u ON u.id = r.user_id WHERE u.handle = 'alta-sola'`); n != 0 {
		t.Fatalf("el agente sin proyecto tiene %d accesos", n)
	}

	// Lo que sí puede: su agente, hasta su rol.
	e.cpost(t, "/ajustes/agentes", altaForm("alta-luis", p.ID.String(), "contributor"))
	if n := e.cuenta(t, rolesVivos, "alta-luis", "contributor"); n != 1 {
		t.Fatalf("accesos de alta-luis: %d", n)
	}
}
