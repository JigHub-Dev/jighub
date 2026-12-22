package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"
)

// Etiquetas en las discusiones: las pone quien puede etiquetar issues, las ve quien lee y el filtro no enseña lo oculto.
func TestEtiquetasEnDiscusiones(t *testing.T) {
	m := newModEnv(t)
	e, beto := m.owner, m.other
	ctx := context.Background()
	for _, title := range []string{"Una con etiqueta", "Otra sin ella"} {
		expect(t, e.cpost(t, "/equipo/jig/discusiones", url.Values{"categoria": {"general"}, "titulo": {title}, "texto": {"cuerpo"}}), 303)
	}
	expect(t, e.get(t, "/equipo/jig/discusiones"), 200, "Una con etiqueta") // siembra las etiquetas de la organización
	all, err := e.q.ListOrgLabels(ctx, m.proj.OrgID)
	if err != nil {
		t.Fatal(err)
	}
	var bug string
	for _, l := range all {
		if l.Name == "bug" {
			bug = l.ID.String()
		}
	}
	const poner, filtro = "/equipo/jig/discusiones/1/etiquetas", "/equipo/jig/discusiones?etiqueta=bug"

	beto.cpost(t, poner, url.Values{"etiqueta": {bug}})
	if b := body(e.get(t, filtro)); strings.Contains(b, "Una con etiqueta") {
		t.Fatal("sin permiso de triaje no se etiqueta")
	}
	if b := body(beto.get(t, "/equipo/jig/discusiones/1")); strings.Contains(b, "Cambiar etiquetas") {
		t.Error("el formulario es de quien puede etiquetar")
	}
	expect(t, e.cpost(t, poner, url.Values{"etiqueta": {bug}}), 303)
	expect(t, e.get(t, "/equipo/jig/discusiones/1"), 200, "Cambiar etiquetas", "Quitar la etiqueta bug")
	if b := expect(t, beto.get(t, filtro), 200, "Una con etiqueta"); strings.Contains(b, "Otra sin ella") {
		t.Error("el filtro deja fuera las que no la llevan")
	}
	if b := body(beto.get(t, "/equipo/jig/discusiones?etiqueta=nada")); strings.Contains(b, "Una con etiqueta") || strings.Contains(b, "Otra sin ella") {
		t.Error("una etiqueta que no existe no deja pasar nada")
	}

	expect(t, e.cpost(t, "/equipo/jig/discusiones/1/estado", url.Values{"accion": {"ocultar"}}), 303)
	if b := body(beto.get(t, filtro)); strings.Contains(b, "Una con etiqueta") {
		t.Error("el filtro enseña una oculta")
	}
	expect(t, e.get(t, filtro), 200, "Una con etiqueta")

	expect(t, e.cpost(t, poner, url.Values{"accion": {"quitar"}, "etiqueta": {bug}}), 303)
	if b := body(e.get(t, filtro)); strings.Contains(b, "Una con etiqueta") {
		t.Error("quitada, el filtro ya no la trae")
	}
}
