package api_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/hechos"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// Lo que un agente hace con el proyecto sale en su actividad con él y con quien responde por él, y solo a los miembros.
func TestLaVisibilidadCambiadaPorUnAgenteSaleEnLaActividad(t *testing.T) {
	m := withAccounts(t)
	m.projectRole(t, m.priv, m.ana, "owner")
	m.projectRole(t, m.priv, m.bot, "contributor")
	bot := m.token(t, m.bot, m.ana, authz.ProjectRead, authz.ProjectVisibility)
	const base = "/api/v1/projects/acme/cerrado"
	if code, obj, _ := m.send("PUT", base+"/visibility", bot, `{"visibility":"public"}`); code != 200 {
		t.Fatalf("publicar: %d %v", code, obj)
	}
	titles, raw, _ := m.poll(t, base+"/events", bot)
	if !slices.Contains(titles, "El proyecto pasó de privado a público") {
		t.Fatalf("no sale en la actividad: %v", titles)
	}
	for _, want := range []string{`"actor":"` + m.bot.Handle + `"`, `"responsible":"` + m.ana.Handle + `"`, `"type":"` + hechos.Visibility + `"`} {
		if !strings.Contains(raw, want) {
			t.Fatalf("falta %s en %s", want, raw)
		}
	}
	if strings.Contains(raw, "_id\"") {
		t.Fatalf("la actividad enseña identificadores internos: %s", raw)
	}
	for _, k := range webhooks.FeedKinds(false) {
		if hechos.Is(k) {
			t.Fatalf("quien no es miembro recibiría %s", k)
		}
	}
}

// Encender y apagar el sitio queda en la actividad, una vez cada uno.
func TestElSitioEncendidoPorUnAgenteSaleEnLaActividad(t *testing.T) {
	f := setup(t)
	f.withTools(t)
	f.a.SetSites(api.SiteTools{
		URL:         func(label string) string { return "https://" + label + ".paginas.test" },
		Withdrawn:   func(context.Context, store.Project) (bool, error) { return false, nil },
		FolderCheck: func(context.Context, store.Project, string) (uint64, bool, error) { return 7, false, nil },
	})
	f.projectRole(t, f.priv, f.ana, "owner")
	f.projectRole(t, f.priv, f.bot, "maintainer")
	bot := f.token(t, f.bot, f.ana, authz.ProjectRead, authz.ProjectVisibility)
	const base = "/api/v1/projects/acme/cerrado"
	for _, step := range [][2]string{{"PUT", `{}`}, {"PUT", `{}`}, {"DELETE", ""}, {"DELETE", ""}} {
		if code, obj, _ := f.send(step[0], base+"/site", bot, step[1]); code >= 300 {
			t.Fatalf("%s: %d %v", step[0], code, obj)
		}
	}
	titles, _, _ := f.poll(t, base+"/events", bot)
	if got := strings.Join(titles, ","); got != "Se encendió el sitio web,Se apagó el sitio web" {
		t.Fatalf("actividad: %s", got)
	}
	// El sitio de un proyecto privado no cambia quién ve nada: sin aviso.
	var n int
	if err := f.pool.QueryRow(context.Background(), `SELECT count(*) FROM notifications WHERE kind = 'visibilidad'`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("avisos de un sitio privado: %d %v", n, err)
	}
}
