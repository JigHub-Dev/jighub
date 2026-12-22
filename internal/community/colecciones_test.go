package community_test

import (
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/community"
)

func TestDireccionesDeColeccion(t *testing.T) {
	for in, want := range map[string]string{
		"Agentes para empezar":  "agentes-para-empezar",
		"Ñandú & café":          "nandu-cafe",
		"  --Rust 2026--  ":     "rust-2026",
		"!!":                    "coleccion",
		"Nueva":                 "coleccion",
		strings.Repeat("a", 90): strings.Repeat("a", 60),
	} {
		if got := community.CollectionSlug(in); got != want {
			t.Errorf("CollectionSlug(%q) = %q, quería %q", in, got, want)
		}
		if !community.ValidCollectionSlug(community.CollectionSlug(in)) {
			t.Errorf("la dirección derivada de %q no es válida", in)
		}
	}
	if community.ValidCollectionSlug("nueva") || community.ValidCollectionSlug("A") || community.ValidCollectionSlug("a_b") {
		t.Error("direcciones inválidas aceptadas")
	}
	if !community.ValidTopic("control-de-versiones") || community.ValidTopic("Mal Tema") || community.ValidTopic("x") {
		t.Error("temas válidos e inválidos")
	}
}

func TestColeccionesSoloPublicosListados(t *testing.T) {
	e := newEnv(t)
	if _, err := e.pool.Exec(e.ctx, `UPDATE projects SET listed = true WHERE id = $1`, e.proj.ID); err != nil {
		t.Fatal(err)
	}
	c, err := e.svc.SaveCollection(e.ctx, community.Collection{Title: "Herramientas", OrgID: &e.org.ID}, []string{"acme/herramientas"}, e.ana.ID)
	if err != nil || c.Slug != "herramientas" {
		t.Fatalf("crear: %+v %v", c, err)
	}
	// Un proyecto no listado no entra, y un rechazo no toca lo guardado.
	if _, err := e.pool.Exec(e.ctx, `UPDATE projects SET listed = false WHERE id = $1`, e.proj.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SaveCollection(e.ctx, c, []string{"acme/herramientas"}, e.ana.ID); !community.IsUser(err) {
		t.Fatalf("un proyecto no listado no entra: %v", err)
	}
	// Ya guardado, al leer se vuelve a filtrar.
	got, _ := e.svc.CollectionBySlug(e.ctx, "herramientas")
	if got.N != 0 || got.Total != 1 {
		t.Errorf("N y Total: %+v", got)
	}
	if ids, _ := e.svc.CollectionProjects(e.ctx, c.ID); len(ids) != 0 {
		t.Errorf("no se muestra: %v", ids)
	}
	// La dirección no cambia al editar; el título sí.
	if _, err := e.pool.Exec(e.ctx, `UPDATE projects SET listed = true WHERE id = $1`, e.proj.ID); err != nil {
		t.Fatal(err)
	}
	c.Title, c.Slug = "Otras herramientas", "cambiada"
	if _, err := e.svc.SaveCollection(e.ctx, c, []string{"acme/herramientas", "ACME/Herramientas"}, e.ana.ID); err != nil {
		t.Fatal(err)
	}
	got, err = e.svc.CollectionBySlug(e.ctx, "herramientas")
	if err != nil || got.Title != "Otras herramientas" || got.N != 1 {
		t.Errorf("editar conserva la dirección y quita repetidos: %+v %v", got, err)
	}
	if _, err := e.svc.CollectionBySlug(e.ctx, "cambiada"); err == nil {
		t.Error("la dirección no se cambia")
	}
	// Dirección repetida y borrado.
	if _, err := e.svc.SaveCollection(e.ctx, community.Collection{Title: "Herramientas"}, nil, e.ana.ID); !community.IsUser(err) {
		t.Errorf("dirección repetida: %v", err)
	}
	if err := e.svc.DeleteCollection(e.ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.CollectionBySlug(e.ctx, "herramientas"); err == nil {
		t.Error("borrada")
	}
	_ = uuid.Nil
}
