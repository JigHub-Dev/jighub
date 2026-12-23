package api

// Filtros de la bandeja por tipo de aviso y por proyecto, los mismos de «Para mirar».

import (
	"net/http"
	"slices"
	"strings"

	"jighub/internal/conv"
)

// noticeTypeKeys son los valores de `type`.
func noticeTypeKeys() []string {
	keys := make([]string, len(conv.NoticeTypes))
	for i, t := range conv.NoticeTypes {
		keys[i] = t.Key
	}
	return keys
}

type noticeFilter struct{ Type, Project string }

// ok contesta 422 si el filtro no se entiende.
func (f noticeFilter) ok(w http.ResponseWriter) bool {
	switch {
	case f.Type != "" && !slices.Contains(noticeTypeKeys(), f.Type):
		failChoice(w, http.StatusUnprocessableEntity, "invalid", "type", noticeTypeKeys())
	case f.Project != "" && strings.Count(f.Project, "/") != 1:
		fail(w, http.StatusUnprocessableEntity, "invalid", "project se escribe organización/proyecto.")
	default:
		return true
	}
	return false
}

func (f noticeFilter) match(kind, project string) bool {
	return (f.Type == "" || conv.NoticeType(kind) == f.Type) && (f.Project == "" || strings.EqualFold(project, f.Project))
}
