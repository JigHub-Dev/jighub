package web_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"jighub/internal/autoria"
	"jighub/internal/store"
)

// Los avisos de «voy a tocar» de todo el proyecto salen en la pantalla Enjambre, escapados y solo para miembros.
func TestElEnjambreEnsenaLosAvisosDeIntencion(t *testing.T) {
	e := newVivoEnv(t)
	e.login(t)
	ctx := context.Background()
	ana, err := e.q.GetUserByHandle(ctx, "ana")
	if err != nil {
		t.Fatal(err)
	}
	org, err := e.q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := autoria.DeclareIntent(ctx, e.pool(t), p.ID, ana.ID,
		autoria.Intent{Agent: "bot-aviso", Path: "src/pagos", Note: "cambio <script>x()</script>"}, time.Hour, time.Now()); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/equipo/jig/enjambre", "/equipo/jig/enjambre/vivo"} {
		got := expect(t, e.get(t, path), http.StatusOK, "Avisaron que van a tocar", "bot-aviso", "src/pagos", "&lt;script&gt;")
		mustNotContain(t, path, got, "<script>x()")
	}
	if _, err := e.q.SetProjectVisibility(ctx, store.SetProjectVisibilityParams{ID: p.ID, Visibility: "public"}); err != nil {
		t.Fatal(err)
	}
	e.cookie = nil
	for _, path := range []string{"/equipo/jig/enjambre", "/equipo/jig/enjambre/vivo"} {
		got := expect(t, e.get(t, path), http.StatusOK)
		mustNotContain(t, path, got, "Avisaron que van a tocar", "bot-aviso", "src/pagos")
	}
}
