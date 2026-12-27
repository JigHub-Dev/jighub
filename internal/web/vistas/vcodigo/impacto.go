package vcodigo

import (
	"context"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"net/url"
	"strconv"
	"strings"
)

// SymImpactVM es el dato de la página.
type SymImpactVM struct {
	vbase.Page
	Project    string
	Base       string
	What       string // «@12» o «la propuesta #3»
	BackHref   string
	Note       string // por qué no se buscó
	Err        string
	Headline   string
	Symbols    []SymImpactRow
	Left       string // lo del cambio que no se llegó a mirar
	Unsearched []vbase.GlobalCodeSkipVM
	Stopped    string
	NextURL    string
	FirstURL   string
	// URL y Version son del panel de la página de la propuesta (parte=panel): la página entera de esta búsqueda y la versión mirada.
	URL     string
	Version int
}

// SymImpactRow es una definición tocada.
type SymImpactRow struct {
	Name      string
	Kind      string
	KindLabel string
	What      string
	Where     string // ruta:línea antes del cambio
	Href      string
	Sig       string
	NewSig    string
	MovedTo   string
	Projects  []vbase.SymUsesProjectVM
}

// impactURL es la página de afectados fuera de un @N (clave «cambio») o de una propuesta («propuesta»).
func ImpactURL(projectBase, key string, n uint64) string {
	return "/buscar/afectados?" + url.Values{"proyecto": {strings.TrimPrefix(projectBase, "/")}, key: {strconv.FormatUint(n, 10)}}.Encode()
}

// impactPanelFiles dice de un proyecto cuántos archivos lo usan y si alguno es seguro.
func impactPanelFiles(ctx context.Context, p vbase.SymUsesProjectVM) string {
	certainty := textos.CodigoBuscaPossible
	for _, f := range p.Files {
		if f.Sure {
			certainty = textos.CodigoBuscaCertain
		}
	}
	return textos.CodigoBuscaFiles.T(ctx, len(p.Files)) + ", " + certainty.T(ctx)
}

// impactPanelSkipped nombra los proyectos (todos legibles) que no se miraron enteros.
func impactPanelSkipped(list []vbase.GlobalCodeSkipVM) string {
	names := make([]string, len(list))
	for i, x := range list {
		names[i] = x.Name
	}
	return strings.Join(names, ", ")
}
