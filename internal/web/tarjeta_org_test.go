package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Tarjeta social de una organización: solo cuenta lo público y lo privado no se distingue de lo que no existe.
func TestTarjetaDeOrganizacion(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t)
	anon := &env{h: e.h, q: e.q}

	// Privada: 404, igual que una organización que no existe, tenga o no sesión quien pregunta.
	setOrgPrivate(t, e, "equipo", true)
	missing := anon.get(t, "/nadie/tarjeta.png")
	if missing.Code != http.StatusNotFound {
		t.Fatalf("organización inexistente: %d", missing.Code)
	}
	for name, who := range map[string]*env{"anónimo": anon, "dueña": e} {
		if w := who.get(t, "/equipo/tarjeta.png"); w.Code != http.StatusNotFound {
			t.Errorf("privada (%s): %d", name, w.Code)
		}
	}
	// Pública se ve aunque todavía no tenga proyectos públicos.
	setOrgPrivate(t, e, "equipo", false)
	if w := anon.get(t, "/equipo/tarjeta.png"); w.Code != http.StatusOK {
		t.Errorf("pública sin proyectos: %d", w.Code)
	}

	publicJig(t, e)
	eq, _ := e.q.GetOrgBySlug(ctx, "equipo")
	if _, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: eq.ID, Slug: "secreto", Name: "secreto", JigdProject: "secreto", Visibility: "private"}); err != nil {
		t.Fatal(err)
	}
	w := anon.get(t, "/equipo/tarjeta.png")
	if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/png" || !strings.HasPrefix(w.Body.String(), "\x89PNG") {
		t.Fatalf("tarjeta: %d %q", w.Code, w.Header().Get("Content-Type"))
	}
	if !strings.Contains(w.Header().Get("Cache-Control"), "public") || w.Header().Get("ETag") == "" {
		t.Errorf("se guarda y lleva ETag: %q %q", w.Header().Get("Cache-Control"), w.Header().Get("ETag"))
	}
	expect(t, anon.get(t, "/equipo"), 200, `http://localhost:8080/equipo/tarjeta.png?v=`)
}
