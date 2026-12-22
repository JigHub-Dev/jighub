package web_test

// Lo que sale marcado en /dispositivo y lo que pasa al aprobar sin marcar nada.

import (
	"context"
	"net/url"
	"regexp"
	"testing"

	"jighub/internal/store"
)

func marcado(body, name, value string) bool {
	return regexp.MustCompile(`name="` + name + `" value="` + regexp.QuoteMeta(value) + `"\s+checked`).MatchString(body)
}

func TestDispositivoMarcaSoloElUnicoProyecto(t *testing.T) {
	e := newDeviceEnv(t)
	m := nuevaMaquina(t, "203.0.113.70")
	_, user := e.begin(t, m, "jig")
	code := url.Values{"user_code": {user}}

	b := expect(t, e.cpost(t, "/dispositivo", code), 200, "equipo/jig", "marca un proyecto o elige «Todos»")
	if !marcado(b, "proyecto", e.jig.ID.String()) || !marcado(b, "alcance", "algunos") || marcado(b, "alcance", "todo") {
		t.Fatal("con un solo proyecto sale marcado, y el alcance sigue en «Solo los que marque»")
	}

	otro, err := e.q.CreateProject(context.Background(), store.CreateProjectParams{OrgID: e.equipo.ID, Slug: "otro", Name: "otro", JigdProject: "otro", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	b = expect(t, e.cpost(t, "/dispositivo", code), 200, "equipo/jig", "equipo/otro")
	if marcado(b, "proyecto", e.jig.ID.String()) || marcado(b, "proyecto", otro.ID.String()) || marcado(b, "alcance", "todo") {
		t.Fatal("con varios no se marca ninguno ni se amplía el alcance")
	}
}

func TestDispositivoAprobarSinMarcarNada(t *testing.T) {
	e := newDeviceEnv(t)
	m := nuevaMaquina(t, "203.0.113.71")
	_, user := e.begin(t, m, "jig")
	vacio := url.Values{"user_code": {user}, "permiso": {"project.land"}, "alcance": {"algunos"}}

	// Con un solo proyecto, si la persona lo desmarcó, se le respeta: no vuelve marcado ni se aprueba.
	b := expect(t, e.cpost(t, "/dispositivo/aprobar", vacio), 200, "No se aprobó: falta marcar un proyecto", "equipo/jig")
	if marcado(b, "proyecto", e.jig.ID.String()) || !marcado(b, "permiso", "project.land") {
		t.Fatal("al volver manda lo que la persona marcó")
	}
	// Sin sesión confirmada tampoco se pide confirmar algo que no puede aprobar nada.
	e.activarTOTP(t)
	recent := e.cookie
	e.cookie = e.sesionSinConfirmar(t, "ana")
	expect(t, e.cpost(t, "/dispositivo/aprobar", vacio), 200, "No se aprobó: falta marcar un proyecto")
	e.cookie = recent
	if n := e.cuenta(t, `SELECT count(*) FROM oauth_grants WHERE jkt <> ''`); n != 0 {
		t.Fatal("aprobó sin nada marcado")
	}
	expect(t, e.cpost(t, "/dispositivo/aprobar", url.Values{"user_code": {"BBBB-BBBB"}, "alcance": {"algunos"}}), 404, "no existe o ya venció")
}

// Que otra persona te sume a su proyecto no lo pone en tu máquina: ni al registrar ni en el token de una ya registrada.
func TestRunnerNoRecibeProyectosQueNadieEligio(t *testing.T) {
	e := newDeviceEnv(t)
	m := nuevaMaquina(t, "203.0.113.73")
	device, user := e.begin(t, m, "jig-runner")
	expect(t, e.cpost(t, "/dispositivo/aprobar", url.Values{"user_code": {user}, "nombre": {"mini"}, "proyecto": {e.jig.ID.String()}}), 200, "Runner registrado")
	got, out := e.poll(t, m, "jig-runner", device)
	if got != 200 || jwtClaims(t, out)["scope"] != "project:jig:run" {
		t.Fatalf("recoger: %d %v", got, out)
	}

	ana := mustUser(t, e.env, "ana")
	if err := e.q.AddOrgMember(context.Background(), store.AddOrgMemberParams{OrgID: e.acme.ID, UserID: ana.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	nuevo, err := e.q.CreateProject(context.Background(), store.CreateProjectParams{OrgID: e.equipo.ID, Slug: "nuevo", Name: "nuevo", JigdProject: "nuevo", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	got, out = e.refresh(t, m, "jig-runner", out["refresh_token"].(string))
	if got != 200 || jwtClaims(t, out)["scope"] != "project:jig:run" {
		t.Fatalf("el token sumó %s o el de acme sin que nadie los eligiera: %d %v", nuevo.Slug, got, out)
	}
}

func TestDispositivoRunnerSinMarcarNada(t *testing.T) {
	e := newDeviceEnv(t)
	m := nuevaMaquina(t, "203.0.113.72")
	_, user := e.begin(t, m, "jig-runner")
	b := expect(t, e.cpost(t, "/dispositivo", url.Values{"user_code": {user}}), 200, "Para aprobar, marca al menos un proyecto")
	if marcado(b, "proyecto", e.jig.ID.String()) {
		t.Fatal("a un runner no se le marca ningún proyecto por omisión, ni siquiera el único")
	}
	expect(t, e.cpost(t, "/dispositivo/aprobar", url.Values{"user_code": {user}, "nombre": {"mini"}}), 200, "No se registró: falta marcar", `value="mini"`)
	if n := e.cuenta(t, `SELECT count(*) FROM runners`); n != 0 {
		t.Fatal("registró un runner sin proyectos")
	}
}
