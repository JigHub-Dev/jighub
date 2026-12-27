package vcodigo

import (
	"context"

	"jighub/internal/deps"
	"jighub/internal/textos"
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
func depsMapImports(ctx context.Context, e deps.MapEdge) string {
	switch {
	case e.ImportFiles > 0:
		return textos.CodigoAnalisisArchivosImportan.T(ctx, e.ImportFiles)
	case e.ImportsComplete:
		return textos.CodigoAnalisisSinImportar.T(ctx)
	}
	return textos.CodigoAnalisisSinMirar.T(ctx)
}

func depsMapWants(ctx context.Context, u deps.MapUse) string {
	switch {
	case u.Spec != "" && u.Version != "" && u.Spec != u.Version:
		return textos.CodigoAnalisisEspecBloqueada.T(ctx, u.Spec, u.Version)
	case u.Spec != "":
		return u.Spec
	}
	return u.Version
}
