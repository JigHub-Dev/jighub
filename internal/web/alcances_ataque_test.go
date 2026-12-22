package web_test

// Ataques al alcance del token de máquina: llenar de proyectos públicos ajenos el token de los demás hasta que jigd lo rechace, y
// entrar cambios en un proyecto archivado.

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
	"jighub/internal/tokens"
)

func (e *devEnv) flood(t *testing.T, org store.Organization, prefix, visibility string, n int) []store.Project {
	t.Helper()
	var out []store.Project
	for i := range n {
		slug := fmt.Sprintf("%s-con-un-nombre-bien-largo-%03d", prefix, i)
		p, err := e.q.CreateProject(context.Background(), store.CreateProjectParams{OrgID: org.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: visibility})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, p)
	}
	return out
}

func TestPublicosAjenosNoLlenanElToken(t *testing.T) {
	e := newDeviceEnv(t)
	foreign := e.flood(t, e.acme, "ajeno", "public", 120)

	m := nuevaMaquina(t, "203.0.113.60")
	access := e.conectar(t, m, url.Values{"alcance": {"todo"}, "permiso": {"project.land"}})
	if len(access) > tokens.MaxTokenBytes {
		t.Fatalf("el token no le cabe a jigd: %d bytes", len(access))
	}
	if c := jwtClaims(t, map[string]any{"access_token": access}); c["scope"] != "project:jig:land project:jig:read" {
		t.Fatalf("solo lo propio: %v", c["scope"])
	}

	// El público ajeno que se marca por su nombre sí entra, y solo para leer.
	other := nuevaMaquina(t, "203.0.113.61")
	access = e.conectar(t, other, url.Values{"alcance": {"algunos"}, "proyecto": {e.jig.ID.String(), foreign[7].ID.String()}})
	scopes := jwtClaims(t, map[string]any{"access_token": access})["scope"].(string)
	if !strings.Contains(scopes, "project:"+foreign[7].JigdProject+":read") || strings.Contains(scopes, foreign[7].JigdProject+":land") || strings.Contains(scopes, foreign[8].JigdProject) {
		t.Fatalf("el marcado: %s", scopes)
	}
}

// Ataque: meter a otra persona, sin que acepte, en cientos de proyectos propios para que su token no le quepa a jigd. Lo que ya
// tenía no se le cae, aunque los nombres nuevos vayan antes por orden alfabético.
func TestQuienTeMeteEnCientosDeProyectosNoTeDejaSinJig(t *testing.T) {
	e := newDeviceEnv(t)
	ana := mustUser(t, e.env, "ana")
	for _, p := range e.flood(t, e.acme, "ajeno", "private", 120) {
		e.sql(t, `INSERT INTO project_roles (org_id, project_id, user_id, role) VALUES ($1, $2, $3, 'contributor')`, e.acme.ID, p.ID, ana.ID)
	}
	m := nuevaMaquina(t, "203.0.113.62")
	device, user := e.begin(t, m, "jig")
	expect(t, e.cpost(t, "/dispositivo/aprobar", url.Values{"user_code": {user}, "alcance": {"todo"}, "permiso": {"project.land"}}), 200, "Máquina conectada", "No caben todos")
	got, out := e.poll(t, m, "jig", device)
	if got != 200 {
		t.Fatalf("recoger: %d %v", got, out)
	}
	access := out["access_token"].(string)
	scopes := jwtClaims(t, out)["scope"].(string)
	if len(access) > tokens.MaxTokenBytes || !strings.Contains(scopes, "project:jig:land") || !strings.Contains(scopes, "project:ajeno-") {
		t.Fatalf("cabe y conserva lo que ya tenía: %d bytes, %s", len(access), scopes)
	}
}

// Ataque: con cientos de proyectos de otros en la instalación, quien la administra sigue pudiendo entrar: administrar no los
// mete en su token.
func TestAdministrarNoLlenaElToken(t *testing.T) {
	e := newDeviceEnv(t)
	foreign := e.flood(t, e.acme, "ajeno", "private", 120)
	e.sql(t, `UPDATE users SET is_instance_admin = true WHERE id = $1`, mustUser(t, e.env, "ana").ID)

	m := nuevaMaquina(t, "203.0.113.64")
	access := e.conectar(t, m, url.Values{"alcance": {"todo"}, "permiso": {"project.land"}})
	if c := jwtClaims(t, map[string]any{"access_token": access}); c["scope"] != "project:jig:land project:jig:read" {
		t.Fatalf("solo donde tiene un rol: %v", c["scope"])
	}
	// Uno ajeno se pide por su nombre.
	other := nuevaMaquina(t, "203.0.113.65")
	access = e.conectar(t, other, url.Values{"alcance": {"algunos"}, "proyecto": {foreign[3].ID.String()}})
	if c := jwtClaims(t, map[string]any{"access_token": access}); c["scope"] != "project:"+foreign[3].JigdProject+":read" {
		t.Fatalf("el elegido: %v", c["scope"])
	}
}

func TestArchivadoSoloLectura(t *testing.T) {
	e := newDeviceEnv(t)
	m := nuevaMaquina(t, "203.0.113.63")
	device, user := e.begin(t, m, "jig")
	expect(t, e.cpost(t, "/dispositivo/aprobar", url.Values{"user_code": {user}, "alcance": {"todo"}, "permiso": {"project.land"}}), 200, "Máquina conectada")
	got, out := e.poll(t, m, "jig", device)
	if got != 200 || !strings.Contains(jwtClaims(t, out)["scope"].(string), "project:jig:land") {
		t.Fatalf("antes de archivar: %d %v", got, out)
	}
	e.sql(t, `UPDATE projects SET archived_at = now() WHERE id = $1`, e.jig.ID)
	got, out = e.refresh(t, m, "jig", out["refresh_token"].(string))
	if got != 200 || jwtClaims(t, out)["scope"] != "project:jig:read" {
		t.Fatalf("archivado: %d %v", got, out)
	}
}

// A quien lo meten en un proyecto sin preguntar puede salir; solo se quita lo suyo.
func TestSalirDeUnProyectoDondeTeMetieron(t *testing.T) {
	e := newDeviceEnv(t)
	ana := mustUser(t, e.env, "ana")
	p := e.flood(t, e.acme, "ajeno", "private", 1)[0]
	other, err := e.q.CreateUser(context.Background(), store.CreateUserParams{Handle: "otra", DisplayName: "otra"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{ana.ID, other.ID} {
		e.sql(t, `INSERT INTO project_roles (org_id, project_id, user_id, role) VALUES ($1, $2, $3, 'contributor')`, e.acme.ID, p.ID, id)
	}
	path := "/" + e.acme.Slug + "/" + p.Slug + "/dejar"
	expect(t, e.cpost(t, path, url.Values{}), 303)
	if n := e.cuenta(t, `SELECT count(*) FROM project_roles WHERE project_id = $1 AND user_id = $2`, p.ID, ana.ID); n != 0 {
		t.Fatalf("sigue dentro: %d", n)
	}
	if n := e.cuenta(t, `SELECT count(*) FROM project_roles WHERE project_id = $1`, p.ID); n != 1 {
		t.Fatalf("quitó el acceso de otra: %d", n)
	}
	// Ya fuera, el proyecto no existe para ella.
	expect(t, e.cpost(t, path, url.Values{}), 404)
}
