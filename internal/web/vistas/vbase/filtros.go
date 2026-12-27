package vbase

import (
	"context"

	"jighub/internal/issues"
	"jighub/internal/textos"
)

// FiltersVM es el dato de la pantalla de filtros guardados.
type FiltersVM struct {
	Page
	Base       string // /org/proyecto/filtros
	IssuesBase string
	Who        issues.FilterUser
	Filters    []issues.SavedFilter
}

// shownFilters son los de la barra de la lista: los fijados y, si se está mirando uno sin fijar, ese.
func shownFilters(all []issues.SavedFilter, q string) []issues.SavedFilter {
	var out []issues.SavedFilter
	for _, f := range all {
		if f.Pinned || f.Search == q {
			out = append(out, f)
		}
	}
	return out
}

// savedAs dice si la búsqueda que se mira ya está guardada: entonces no se ofrece guardarla otra vez.
func savedAs(all []issues.SavedFilter, q string) bool {
	for _, f := range all {
		if f.Search == q {
			return true
		}
	}
	return false
}

func filtersOf(all []issues.SavedFilter, shared bool) []issues.SavedFilter {
	var out []issues.SavedFilter
	for _, f := range all {
		if f.Shared == shared {
			out = append(out, f)
		}
	}
	return out
}

func filterConfirm(ctx context.Context, f issues.SavedFilter) string {
	if f.Shared {
		return textos.IssuesIFiltroBorrarCompartido.T(ctx, f.Name)
	}
	return textos.IssuesIFiltroBorrarPropio.T(ctx, f.Name)
}
