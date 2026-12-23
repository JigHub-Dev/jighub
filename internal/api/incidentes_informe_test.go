package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// El informe y las cifras, por la API y por jh: las notas solo llegan a los miembros y quien no tiene acceso no ve nada.
func TestIncidentReportAndMetrics(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	f.withToolsJig(t, incidentesJig)
	f.botEnCerrado(t, "contributor")
	for _, p := range []store.Project{f.pub, f.priv} {
		if _, err := f.q.InsertIncidentNote(ctx, store.InsertIncidentNoteParams{ProjectID: p.ID, IncidentID: 3, AuthorID: &f.ana.ID, Body: "nota reservada"}); err != nil {
			t.Fatal(err)
		}
	}
	report := func(path, token string) (int, http.Header, string) {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		f.h.ServeHTTP(w, req)
		return w.Code, w.Header(), w.Body.String()
	}
	const priv, pub = "/api/v1/projects/acme/cerrado/incidents/", "/api/v1/projects/acme/abierto/incidents/"

	code, h, body := report(priv+"3/report", f.token(t, f.ana, f.ana, authz.ProjectRead))
	if code != 200 || !strings.HasPrefix(h.Get("Content-Type"), "text/markdown") || !strings.Contains(h.Get("Content-Disposition"), "incidente-cerrado-3.md") {
		t.Fatalf("miembro: %d %v %s", code, h, body)
	}
	for _, want := range []string{"# Incidente #3 de acme/cerrado", "INICIO DEL TEXTO AJENO", "falla el login", "TestLogin", "nota reservada"} {
		if !strings.Contains(body, want) {
			t.Errorf("falta %q:\n%s", want, body)
		}
	}
	eva, err := f.q.CreateUser(ctx, store.CreateUserParams{Handle: "eva", DisplayName: "Eva"})
	if err != nil {
		t.Fatal(err)
	}
	if code, _, body := report(pub+"3/report", f.token(t, eva, eva, authz.ProjectRead)); code != 200 || strings.Contains(body, "nota reservada") {
		t.Errorf("público sin ser miembro: %d %s", code, body)
	}
	if code, _, body := report(priv+"3/report", f.token(t, f.beto, f.beto, authz.ProjectRead)); code != 404 || strings.Contains(body, "login") {
		t.Errorf("sin acceso: %d %s", code, body)
	}
	if code, _, _ := report(priv+"99/report", f.token(t, f.ana, f.ana, authz.ProjectRead)); code != 404 {
		t.Errorf("incidente que no existe: %d", code)
	}
	if code, _, _ := f.send("GET", priv+"metrics", f.token(t, f.beto, f.beto, authz.ProjectRead), ""); code != 404 {
		t.Errorf("cifras sin acceso: %d", code)
	}
	if code, _, _ := f.send("GET", priv+"metrics?days=1000", f.token(t, f.ana, f.ana, authz.ProjectRead), ""); code != 400 {
		t.Errorf("rango imposible: %d", code)
	}

	jh := jhDe(t, f.servidor(t), f.token(t, f.bot, f.ana, authz.ProjectRead, authz.UserRead))
	for _, c := range []struct {
		code int
		args []string
		want string
	}{
		{0, []string{"incidente", "informe", "acme/cerrado", "3"}, "falla el login"},
		{0, []string{"incidente", "metricas", "acme/cerrado", "--dias", "365", "--por", "mes"}, "Abiertos ahora: 1"},
		{2, []string{"incidente", "metricas", "acme/cerrado", "--por", "siglo"}, "--por"},
	} {
		if code, out := jh(c.args...); code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%v: %d %s", c.args, code, out)
		}
	}
}
