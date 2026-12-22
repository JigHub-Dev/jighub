package community_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/community"
	"jighub/internal/store"
)

func TestFijadosYReadmeDePerfil(t *testing.T) {
	e := newEnv(t)
	o := community.UserOwner(e.ana.ID)

	// Un proyecto privado no se fija; uno público sí, y el orden se conserva.
	priv, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: "privado", Name: "privado", JigdProject: "privado", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetPins(e.ctx, o, []uuid.UUID{priv.ID}); !community.IsUser(err) {
		t.Fatalf("un privado no se fija: %v", err)
	}
	second, err := e.q.EnsureProject(e.ctx, store.EnsureProjectParams{OrgID: e.org.ID, Slug: "segundo", Name: "segundo", JigdProject: "segundo", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.svc.SetPins(e.ctx, o, []uuid.UUID{second.ID, e.proj.ID}); err != nil {
		t.Fatal(err)
	}
	got, _ := e.svc.Pins(e.ctx, o)
	if len(got) != 2 || got[0] != second.ID || got[1] != e.proj.ID {
		t.Fatalf("orden de fijados: %v", got)
	}
	// Repetidos y más de seis se rechazan, y lo anterior queda.
	if err := e.svc.SetPins(e.ctx, o, []uuid.UUID{e.proj.ID, e.proj.ID}); !community.IsUser(err) {
		t.Errorf("repetido: %v", err)
	}
	if err := e.svc.SetPins(e.ctx, o, make([]uuid.UUID, community.MaxPins+1)); !community.IsUser(err) {
		t.Errorf("más de seis: %v", err)
	}
	if got, _ := e.svc.Pins(e.ctx, o); len(got) != 2 {
		t.Errorf("un rechazo no toca lo fijado: %v", got)
	}
	// Los fijados de una organización son aparte de los de una persona.
	if got, _ := e.svc.Pins(e.ctx, community.OrgOwner(e.org.ID)); len(got) != 0 {
		t.Errorf("la organización no hereda: %v", got)
	}
	// Si un proyecto deja de ser público, deja de listarse.
	if _, err := e.pool.Exec(e.ctx, `UPDATE projects SET visibility='private' WHERE id=$1`, second.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.svc.Pins(e.ctx, o); len(got) != 1 || got[0] != e.proj.ID {
		t.Errorf("solo públicos: %v", got)
	}
	if err := e.svc.SetPins(e.ctx, o, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.svc.Pins(e.ctx, o); len(got) != 0 {
		t.Errorf("quitar todo: %v", got)
	}

	if s, err := community.CleanProfileReadme("  hola\r\nmundo \r\n"); err != nil || s != "hola\nmundo" {
		t.Errorf("limpieza: %q %v", s, err)
	}
	if _, err := community.CleanProfileReadme(strings.Repeat("ñ", community.MaxProfileReadme+1)); !community.IsUser(err) {
		t.Errorf("tope en caracteres, no en bytes: %v", err)
	}
	if _, err := community.CleanProfileReadme(strings.Repeat("ñ", community.MaxProfileReadme)); err != nil {
		t.Errorf("justo en el tope: %v", err)
	}
}
