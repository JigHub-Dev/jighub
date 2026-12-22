package web_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"

	"jighub/internal/accounts"
	"jighub/internal/store"
)

// En duda, el proyecto lleva a la pregunta; la ve quien es dueño y para los demás no existe. «Es otro» lo desliga.
func TestProyectoEnDudaPreguntaAQuienEsDueno(t *testing.T) {
	e := newEnv(t)
	e.login(t)
	ctx := context.Background()
	org := mustOrg(t, e)
	p, err := e.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: "jig"})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := e.q.HoldProject(ctx, store.HoldProjectParams{ID: p.ID, JigdProject: p.JigdProject, SeenMs: 1000}); err != nil || n != 1 {
		t.Fatalf("dejar en duda: %d %v", n, err)
	}
	w := e.get(t, "/equipo/jig/")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/equipo/jig/enlace" {
		t.Fatalf("la portada no lleva a la pregunta: %d %s", w.Code, w.Header().Get("Location"))
	}
	expect(t, e.get(t, "/equipo/jig/enlace"), 200, "Es otro proyecto", "Solo la administración de la instalación")
	if w := e.anon(t, "/equipo/jig/enlace"); w.Code != 404 {
		t.Errorf("sin cuenta: %d", w.Code)
	}
	expect(t, e.cpost(t, "/equipo/jig/enlace", url.Values{"decision": {"otro"}, "visto": {"1000"}}), http.StatusSeeOther)
	if p, err = e.q.GetProjectByID(ctx, p.ID); err != nil || !accounts.Replaced(p.JigdProject) || p.JigdDoubtMs != nil {
		t.Fatalf("desligado: %+v %v", p, err)
	}
	expect(t, e.get(t, "/equipo/jig/enlace"), 200, "para siempre de un solo proyecto de jig", "crea un proyecto nuevo")
}
