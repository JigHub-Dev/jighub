package secciones_test

import (
	"slices"
	"testing"

	"jighub/internal/secciones"
	"jighub/internal/store"
)

func TestRutasDeCadaSeccion(t *testing.T) {
	issues, wiki, disc := []secciones.Section{secciones.Issues}, []secciones.Section{secciones.Wiki}, []secciones.Section{secciones.Discussions}
	for pattern, want := range map[string][]secciones.Section{
		"GET /{org}/{proj}/issues":                      issues,
		"POST /{org}/{proj}/issues/{n}/comentarios":     issues,
		"GET /{org}/{proj}/vivo/issue/{n}":              issues,
		"GET /{org}/{proj}/trabajo/issue/{n}":           issues,
		"POST /{org}/{proj}/hitos/{id}/borrar":          issues,
		"GET /{org}/{proj}/preguntas":                   issues,
		"GET /{org}/{proj}/para-empezar.atom":           issues,
		"GET /{org}/{proj}/issues/-/imagen/{id}":        nil,
		"GET /{org}/{proj}/issues/-/archivo/{id}":       nil,
		"POST /{org}/{proj}/issues/-/imagenes":          issues,
		"POST /{org}/{proj}/ajustes/preguntas":          issues,
		"POST /{org}/{proj}/ajustes/cola":               issues,
		"GET /{org}/{proj}/filtros":                     issues,
		"GET /{org}/{proj}/wiki/-/imagen/{id}":          wiki,
		"GET /{org}/{proj}/discusiones.atom":            disc,
		"POST /{org}/{proj}/discusiones-leidas":         disc,
		"GET /{org}/{proj}/discusiones/-/imagen/{id}":   disc,
		"GET /{org}/{proj}/discusiones/-/archivo/{id}":  disc,
		"GET /{org}/{proj}/wiki.atom":                   wiki,
		"GET /{org}/{proj}/vivo/discussion/{n}":         disc,
		"POST /{org}/{proj}/ajustes/discusiones/{slug}": disc,
		"POST /{org}/{proj}/discusiones/{n}/convertir":  {secciones.Discussions, secciones.Issues},
		"GET /{org}/{proj}/ajustes/secciones":           nil,
		"GET /{org}/{proj}/etiquetas":                   nil,
		"GET /{org}/{proj}/propuestas/{n}":              nil,
		"GET /{org}/{proj}/cola":                        nil,
		"GET /{org}/{proj}/arbol/{ref}/{ruta...}":       nil,
		"GET /issues": nil,
	} {
		if got := secciones.Web(pattern); !slices.Equal(got, want) {
			t.Errorf("Web(%q) = %v, se esperaba %v", pattern, got, want)
		}
	}
	const p = "/api/v1/projects/{org}/{project}"
	for pattern, want := range map[string][]secciones.Section{
		"GET " + p + "/issues":                    issues,
		"GET " + p + "/issue-images/{id}":         nil,
		"POST " + p + "/issue-images":             issues,
		"POST " + p + "/queue/next":               issues,
		"GET " + p + "/questions/{id}":            issues,
		"POST " + p + "/issue-imports":            issues,
		"GET " + p + "/wiki/pages/{slug}":         wiki,
		"PUT " + p + "/discussions/{number}/vote": disc,
		"GET " + p + "/discussion-categories":     disc,
		"GET " + p:                                nil,
		"GET " + p + "/labels":                    nil,
		"GET " + p + "/changes/{tx}/comments":     nil,
		"GET /api/v1/issues":                      nil,
	} {
		if got := secciones.API(pattern); !slices.Equal(got, want) {
			t.Errorf("API(%q) = %v, se esperaba %v", pattern, got, want)
		}
	}
}

// Sin ajuste, todo encendido: las dos columnas nuevas guardan lo apagado.
func TestPorOmisionTodoEncendido(t *testing.T) {
	p := store.Project{DiscussionsOn: true} // como deja la base un proyecto nuevo
	for _, s := range []secciones.Section{secciones.Issues, secciones.Wiki, secciones.Discussions} {
		if secciones.Off(p, s) {
			t.Errorf("%s apagada sin que nadie la apagara", s)
		}
	}
}
