package web_test

import (
	"context"
	"strings"
	"testing"

	"jighub/internal/checks"
	"jighub/internal/store"
)

func TestChangeChecksSection(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	e.get(t, "/equipo/jig/tronco") // el índice del tronco se llena al verlo
	// Sin checks, quien puede reportar ve la sección con el enlace al token de CI ya rellenado.
	b0 := body(e.get(t, "/equipo/jig/cambio/2"))
	for _, want := range []string{"Ninguna CI reportó", "Crear token para CI", "/ajustes/tokens?nombre=CI+de+equipo%2Fjig&amp;permiso=project.read&amp;permiso=project.checks&amp;proyecto=equipo%2Fjig"} {
		if !strings.Contains(b0, want) {
			t.Errorf("sin checks falta %q", want)
		}
	}

	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	svc := checks.New(e.pool(t), e.q)
	bot := checks.Actor{Kind: "user", Name: "ana"}
	for _, in := range []checks.Input{
		{Name: "ci/build", State: "success", Summary: "412 pruebas", URL: "https://ci.example.com/runs/7"},
		{Name: "ci/e2e", State: "failure", Summary: "falló <b>login</b>"},
		{Name: "ci/lint", State: "pending"},
	} {
		if _, _, err := svc.Report(ctx, p, 2, bot, in); err != nil {
			t.Fatal(err)
		}
	}
	w := e.get(t, "/equipo/jig/cambio/2")
	b := body(w)
	if w.Code != 200 {
		t.Fatalf("código %d", w.Code)
	}
	for _, want := range []string{"Comprobaciones automáticas (CI)", "ci/build", "pasó", "412 pruebas", `href="https://ci.example.com/runs/7"`, "ci/e2e", "falló", "falló &lt;b&gt;login&lt;/b&gt;", "ci/lint", "en curso"} {
		if !strings.Contains(b, want) {
			t.Errorf("falta %q", want)
		}
	}
	if strings.Contains(b, "<b>login</b>") {
		t.Error("el resumen de la CI se escapa")
	}
	// Otro cambio sin checks no los muestra.
	if b := body(e.get(t, "/equipo/jig/cambio/3")); strings.Contains(b, "ci/build") {
		t.Error("los checks son por @N")
	}
}
