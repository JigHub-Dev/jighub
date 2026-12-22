package web_test

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// delA deja el proyecto «equipo/jig», privado, con su README leído (y por tanto en las cachés).
func delA(t *testing.T) (*env, store.Project) {
	t.Helper()
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	lastJigd.mu.Lock()
	lastJigd.created = map[string]int64{"jig": time.Now().Add(-time.Hour).UnixMilli()}
	lastJigd.at = map[string]string{"jig:3:README.md": "# SECRETO-DE-A\n"}
	lastJigd.mu.Unlock()
	if _, err := e.pl.Exec(ctx, `UPDATE projects SET visibility = 'private' WHERE jigd_project = 'jig'`); err != nil {
		t.Fatal(err)
	}
	a, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: mustOrg(t, e).ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	e.srv.CompareJig(ctx) // el trabajo aparte anota qué proyecto registró la fila
	expect(t, e.get(t, "/equipo/jig/"), 200, "SECRETO-DE-A")
	return e, a
}

// recrear es borrar y volver a crear «jig» en jig: mismo nombre, mismos números de cambio, otro contenido.
func recrear() {
	lastJigd.mu.Lock()
	defer lastJigd.mu.Unlock()
	lastJigd.created["jig"] = time.Now().UnixMilli()
	lastJigd.at["jig:3:README.md"] = "# CONTENIDO-DE-B\n"
}

func soloB(t *testing.T, e *env, path string) {
	t.Helper()
	w := e.get(t, path)
	html := body(w)
	if w.Code != 200 || strings.Contains(html, "SECRETO-DE-A") || !strings.Contains(html, "CONTENIDO-DE-B") {
		t.Fatalf("%s: %d, secreto de A=%v, contenido de B=%v", path, w.Code, strings.Contains(html, "SECRETO-DE-A"), strings.Contains(html, "CONTENIDO-DE-B"))
	}
}

// A se borra y B se crea con el mismo nombre en la misma organización: quien ve B y nunca vio A no ve nada de A, aunque el
// borrado no haya pasado por las páginas que vacían las cachés.
func TestMismoNombreEnLaMismaOrganizacionNoEnsenaLoViejo(t *testing.T) {
	e, a := delA(t)
	ctx := context.Background()
	if _, err := e.q.DeleteProjectsByJigdName(ctx, store.DeleteProjectsByJigdNameParams{OrgID: a.OrgID, JigdProject: "jig", Ids: []uuid.UUID{a.ID}}); err != nil {
		t.Fatal(err)
	}
	recrear()
	b, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: a.OrgID, Slug: "nuevo", Name: "Nuevo", JigdProject: "jig", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	bea, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "bea", DisplayName: "Bea"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: a.OrgID, ProjectID: b.ID, UserID: &bea.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	e.sessionFor(t, bea.ID)
	soloB(t, e, "/equipo/nuevo/")
	if w := e.get(t, "/equipo/jig/"); w.Code != 404 {
		t.Errorf("la dirección del viejo: %d", w.Code)
	}
}

// Con una sola empresa, el nombre reutilizado cruza organizaciones: B no ve nada de A y quien era de A no ve nada de B. La fila
// vieja queda en duda sin que nadie más lo pida, y no bloquea el nombre a la nueva.
func TestMismoNombreEnOtraOrganizacionNoCruzaNada(t *testing.T) {
	e, a := delA(t)
	ctx := context.Background()
	ana := mustUser(t, e, "ana")
	recrear()
	otra, err := e.q.CreateOrg(ctx, store.CreateOrgParams{Slug: "otra", Name: "Otra"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.q.CreateProject(ctx, store.CreateProjectParams{OrgID: otra.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	carl, err := e.q.CreateUser(ctx, store.CreateUserParams{Handle: "carl", DisplayName: "Carl"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: otra.ID, UserID: carl.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	e.srv.CompareJig(ctx)
	e.sessionFor(t, carl.ID)
	soloB(t, e, "/otra/jig/")
	if w := e.get(t, "/equipo/jig/"); w.Code != 404 {
		t.Errorf("B entra en A: %d", w.Code)
	}
	old, err := e.q.GetProjectByID(ctx, a.ID)
	if err != nil || old.JigdDoubtMs == nil || !old.JigdDoubtTaken {
		t.Fatalf("la fila vieja: %+v %v", old, err)
	}
	soloB(t, e, "/otra/jig/") // el nombre no queda bloqueado para la nueva
	e.sessionFor(t, ana.ID)
	w := e.get(t, "/equipo/jig/")
	if w.Code != http.StatusSeeOther || strings.Contains(body(w), "CONTENIDO-DE-B") {
		t.Errorf("A lee lo de B: %d", w.Code)
	}
}

// Entrar, refrescar, la web y la API no preguntan a jig qué proyecto es: con jig caído se sigue con la última comparación, y lo
// que ella dejó en duda no recibe token ni se enseña.
func TestCanjeRefrescoWebYAPIConJigCaido(t *testing.T) {
	e := newDeviceEnv(t)
	ctx := context.Background()
	jig := lastJigd
	set := func(f func()) {
		jig.mu.Lock()
		defer jig.mu.Unlock()
		f()
	}
	set(func() { jig.created = map[string]int64{"jig": time.Now().Add(-time.Hour).UnixMilli()} })
	e.srv.CompareJig(ctx)
	token := e.newToken(t, "lectura", "project.read")
	m := nuevaMaquina(t, "203.0.113.9")
	device, user := e.begin(t, m, "jig")
	expect(t, e.cpost(t, "/dispositivo/aprobar", url.Values{"user_code": {user}, "alcance": {"todo"}}), 200, "Máquina conectada")

	// asks son las veces que se preguntó a jig qué tiene mientras corre f.
	asks := func(f func()) (n int) {
		var from int
		set(func() { from = len(jig.ops) })
		f()
		set(func() {
			for _, op := range jig.ops[from:] {
				if op == "projects" || op == "project_info" {
					n++
				}
			}
		})
		return n
	}
	var code int
	var out map[string]any
	set(func() { jig.down = true })
	if n := asks(func() { code, out = e.poll(t, m, "jig", device) }); n != 0 || code != 200 || jwtClaims(t, out)["scope"] != "project:jig:read" {
		t.Fatalf("canje con jig caído: %d preguntas, %d %v", n, code, out)
	}
	refresh := out["refresh_token"].(string)
	if n := asks(func() { code, out = e.refresh(t, m, "jig", refresh) }); n != 0 || code != 200 || jwtClaims(t, out)["scope"] != "project:jig:read" {
		t.Fatalf("refresco con jig caído: %d preguntas, %d %v", n, code, out)
	}
	refresh = out["refresh_token"].(string)
	e.srv.CompareJig(ctx) // con jig caído no cambia nada
	if p, err := e.q.GetProjectByID(ctx, e.jig.ID); err != nil || p.JigdDoubtMs != nil {
		t.Fatalf("la comparación fallida tocó la fila: %+v %v", p, err)
	}

	set(func() { jig.down, jig.created["jig"] = false, time.Now().UnixMilli() })
	e.srv.CompareJig(ctx)
	if p, err := e.q.GetProjectByID(ctx, e.jig.ID); err != nil || p.JigdDoubtMs == nil {
		t.Fatalf("recreado: %+v %v", p, err)
	}
	set(func() { jig.down = true })
	if n := asks(func() { code, out = e.refresh(t, m, "jig", refresh) }); n != 0 || code == 200 && strings.Contains(jwtClaims(t, out)["scope"].(string), "project:jig:") {
		t.Errorf("token para un proyecto en duda: %d preguntas, %d %v", n, code, out)
	}
	if n := asks(func() {
		if w := e.get(t, "/equipo/jig/"); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/enlace" {
			t.Errorf("web en duda: %d", w.Code)
		}
		if code, _ := e.api(t, "/api/v1/projects/equipo/jig/trunk", token); code != http.StatusConflict {
			t.Errorf("API en duda: %d", code)
		}
		if w := e.bearerGet(t, "/equipo/jig/versiones.atom", token); w.Code != http.StatusNotFound {
			t.Errorf("con token, fuera del envoltorio de las páginas: %d", w.Code)
		}
	}); n != 0 {
		t.Errorf("web y API preguntaron a jig %d veces", n)
	}
}
