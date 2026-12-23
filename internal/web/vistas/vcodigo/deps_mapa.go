package vcodigo

import (
	"jighub/internal/deps"
	"jighub/internal/web/vistas/vbase"
)

// OrgDepsMapVM es el dato de la página.
type OrgDepsMapVM struct {
	vbase.Page
	Slug, Name string
	From       string // el proyecto donde empieza el cambio; vacío: el orden de todo
	Choices    []string
	Hrefs      map[string]string // nombre del proyecto → su página de dependencias
	Map        deps.Map
	Order      []deps.MapStep
	Drawing    string // SVG ya escapado (deps_mapa_svg.go); vacío sin relaciones
	Off        bool   // sin conexión con jig no se puede leer
}

// depsMapImports dice lo que consta de las importaciones de una relación.
func depsMapImports(e deps.MapEdge) string {
	switch {
	case e.ImportFiles > 0:
		return vbase.Plural(e.ImportFiles, "archivo lo importa", "archivos lo importan")
	case e.ImportsComplete:
		return "Se declara y no se ve importado"
	}
	return "Sin mirar"
}

func depsMapWants(u deps.MapUse) string {
	switch {
	case u.Spec != "" && u.Version != "" && u.Spec != u.Version:
		return u.Spec + " (bloqueada " + u.Version + ")"
	case u.Spec != "":
		return u.Spec
	}
	return u.Version
}
