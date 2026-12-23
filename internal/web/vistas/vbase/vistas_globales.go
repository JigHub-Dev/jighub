package vbase

import (
	"jighub/internal/codesearch"
	"jighub/internal/issues"
	"net/url"
)

// SavedSearchesVM son las guardadas de una clase junto a su caja.
type SavedSearchesVM struct {
	Kind    string // vacío: nada que pintar (sin sesión)
	Current string // lo que se guardaría ahora; vacío: no hay búsqueda
	Views   []issues.View
}

// savedSearchHref es la dirección donde se corre una búsqueda guardada. Las de discusiones de un proyecto (proyecto:org/nombre)
// y las de una organización (org:) van a su lista, que mira también lo privado.
func SavedSearchHref(kind, search string) string {
	switch kind {
	case issues.ViewProjects:
		return IssuesHref("/", search)
	case issues.ViewDiscussions:
		if f, err := codesearch.ParseDiscussionQuery(search); err == nil {
			if org, project, one := discProjectOf(f); one { // la de un proyecto vuelve a su lista
				return IssuesHref("/"+url.PathEscape(org)+"/"+url.PathEscape(project)+"/discusiones", search)
			}
			if f.Org != "" {
				return IssuesHref("/orgs/"+url.PathEscape(f.Org)+"/todas-las-discusiones", search)
			}
		}
		return "/buscar?" + url.Values{"tipo": {"discusiones"}, "q": {search}}.Encode()
	}
	if search == "" {
		return "/issues"
	}
	return IssuesHref("/issues", search)
}

// savedViewActive es la guardada que coincide con la búsqueda que se mira (ya en forma canónica).
func SavedViewActive(views []issues.View, qtext string) (issues.View, bool) {
	for _, v := range views {
		if v.Search == qtext {
			return v, true
		}
	}
	return issues.View{}, false
}
