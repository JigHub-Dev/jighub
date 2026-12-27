package vbase

import "github.com/a-h/templ"

import (
	"context"
	"jighub/internal/idioma"
	"jighub/internal/issues"
	"jighub/internal/textos"
	"strconv"
	"strings"
)

func Nstr(n int) string { return strconv.Itoa(n) }

func RowHref(base string, n int) string { return base + "/" + Nstr(n) }

// issueRowCtx es lo que cambia de una lista a otra: la ruta de issues del proyecto del issue, si hay casilla de lote, el
// proyecto (solo se escribe en la lista entre proyectos) y si una carpeta lo trabaja ahora.
type IssueRowCtx struct {
	Base    string
	Select  bool
	Project string
	Working bool
	Marked  bool            // llega marcado: lo rechazó el último lote
	Unseen  int             // comentarios nuevos desde tu última visita
	Refs    templ.Component // referencias automáticas del título, fuera de su enlace
}

func EventUint(v any) uint64 {
	switch n := v.(type) {
	case float64:
		return uint64(n)
	case int:
		return uint64(n)
	case uint64:
		return n
	}
	return 0
}

// TitleTextIn es un título de un «renamed» como se lee: entrecomillado, o «título eliminado» si ya no está guardado.
func TitleTextIn(ctx context.Context, data map[string]any, field string) string {
	if gone, _ := data[field+"_purged"].(bool); gone {
		return textos.IssuesNTituloEliminado.T(ctx)
	}
	if t := Str(data[field]); t != "" {
		return textos.IssuesNCitado.T(ctx, t)
	}
	return ""
}

// TitleText es TitleTextIn en español, para quien todavía no pasa el idioma.
func TitleText(data map[string]any, field string) string {
	return TitleTextIn(idioma.Con(context.Background(), string(idioma.ES)), data, field)
}

func AssignedTo(i issues.Issue, name string) bool {
	for _, a := range i.Assignees {
		if strings.EqualFold(a.Name, name) {
			return true
		}
	}
	return false
}
