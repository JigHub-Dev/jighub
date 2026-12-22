package web_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"jighub/internal/store"
)

// Archivos de comunidad por defecto de la organización (proyecto `perfil`) y lista de estándares del proyecto.
func TestArchivosPorDefectoYEstandaresDeComunidad(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.login(t) // ana, dueña de «equipo»
	e.get(t, "/equipo/jig/tronco")
	lastJigd.mu.Lock()
	lastJigd.files = map[string]string{
		"CODE_OF_CONDUCT.md": "# Conducta de la casa\n\nTrata bien a la gente.\n",
		"SECURITY.md":        "# Seguridad del proyecto\n\nEscribe a seguridad.\n",
		"CONTRIBUTING.md":    "# Guia del proyecto\n",
	}
	lastJigd.mu.Unlock()
	eq, _ := e.q.GetOrgBySlug(ctx, "equipo")
	jig, _ := e.q.GetProject(ctx, store.GetProjectParams{OrgID: eq.ID, Slug: "jig"})
	perfil, err := e.q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: eq.ID, Slug: "perfil", Name: "perfil", JigdProject: "perfil", Visibility: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET discussions_on = false WHERE id = $1`, jig.ID); err != nil {
		t.Fatal(err)
	}
	e.touchPaths(t, "perfil", "CODE_OF_CONDUCT.md", "SECURITY.md", "CONTRIBUTING.md")
	e.touchPaths(t, "jig", "README.md", "SECURITY.md")

	// La conducta falta en el proyecto y la da `perfil`: se lee de allí, sin copiarse, y la página dice de dónde viene.
	expect(t, e.get(t, "/equipo/jig/comunidad/conducta"), 200, "Conducta de la casa", "Heredado de", "/equipo/perfil/archivo/CODE_OF_CONDUCT.md", "vale el de la organización")
	// El archivo propio manda sobre el de `perfil`.
	if b := expect(t, e.get(t, "/equipo/jig/comunidad/seguridad"), 200, "Seguridad del proyecto"); strings.Contains(b, "Heredado de") || strings.Contains(b, "/equipo/perfil/archivo/SECURITY.md") {
		t.Errorf("la política propia no se marca como heredada: %.300s", b)
	}
	// La guía se hereda también en «Cómo contribuir» y en el formulario de propuesta.
	expect(t, e.get(t, "/equipo/jig/contribuir"), 200, "heredada de", "equipo/perfil", `href="/equipo/jig/comunidad/conducta"`)

	// Quien mantiene ve el checklist con su resumen: README, guía, conducta y seguridad cumplen; lo demás falta.
	expect(t, e.get(t, "/equipo/jig/comunidad"), 200, "Estándares de comunidad", "Cumple 4 de 11", "no sale en la portada pública",
		"heredado de", "equipo/perfil", "Cómo añadirlo", "Abrir Presentación", "Plantillas de issue", "Plantilla de propuesta", "Discusiones activadas")
	// La propia organización `perfil` no se hereda a sí misma.
	if b := expect(t, e.get(t, "/equipo/perfil/comunidad"), 200, "Estándares de comunidad"); strings.Contains(b, "heredado de") {
		t.Errorf("perfil no hereda de perfil: %.300s", b)
	}

	// Sin cuenta, con el proyecto público: se ve la lista, nunca el resumen, y un `perfil` privado no se hereda.
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='public' WHERE id=$1`, jig.ID); err != nil {
		t.Fatal(err)
	}
	anon := &env{h: e.h, q: e.q}
	b := expect(t, anon.get(t, "/equipo/jig/comunidad"), 200, "Estándares de comunidad", "Código de conducta", "Cómo añadirlo")
	if strings.Contains(b, "Cumple") || strings.Contains(b, "Abrir Presentación") || strings.Contains(b, "heredado de") {
		t.Errorf("sin cuenta no hay resumen N de M ni ajustes, y un perfil privado no se hereda: %.400s", b)
	}
	if b = expect(t, anon.get(t, "/equipo/jig/comunidad/conducta"), 200, "Este proyecto no tiene Código de conducta"); strings.Contains(b, "Conducta de la casa") {
		t.Errorf("un perfil privado no se enseña a quien no lo puede leer: %.300s", b)
	}
	// Con `perfil` visible, lo hereda quien mira sin cuenta, pero el resumen sigue siendo de quien mantiene.
	if _, err := e.pool(t).Exec(ctx, `UPDATE projects SET visibility='public' WHERE id=$1`, perfil.ID); err != nil {
		t.Fatal(err)
	}
	expect(t, anon.get(t, "/equipo/jig/comunidad/conducta"), 200, "Conducta de la casa", "Heredado de")
	if b = expect(t, anon.get(t, "/equipo/jig/comunidad"), 200, "heredado de", "equipo/perfil"); strings.Contains(b, "Cumple") {
		t.Errorf("el resumen N de M no sale en la página pública: %.300s", b)
	}
	// Un archivo que no se hereda (la licencia) no cambia; una clave que no existe da 404.
	if w := anon.get(t, "/equipo/jig/comunidad/licencia"); w.Code != http.StatusNotFound {
		t.Errorf("la licencia no tiene página de comunidad: %d", w.Code)
	}
}
