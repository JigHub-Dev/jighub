package vbase

import (
	"context"
	"strconv"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// OrgRulesVM es la pestaña Reglas de la organización.
type OrgRulesVM struct {
	OrgVM
	Rules      store.OrgRule
	Report     accounts.RuleReport
	StrongAuth bool
	Privileges store.OrgMemberPrivilege
	Floor      accounts.ReviewFloor // vistos buenos que pide la organización
}

// ProjectRulesVM es la pestaña Reglas de los ajustes de un proyecto.
type ProjectRulesVM struct {
	ProjectSettingsVM
	OrgRules store.OrgRule
	Own      store.ProjectRule
	// Derived: es un derivado, y la revisión exigida detiene su «traer del original».
	Derived bool
	// Pending son las credenciales anteriores al tope del proyecto que siguen sirviendo en él.
	Pending int
}

func ruleDaysValue(days *int32) string {
	if days == nil {
		return ""
	}
	return strconv.Itoa(int(*days))
}

func visibilityCapText(ctx context.Context, v string) string {
	switch v {
	case authz.VisInternal:
		return textos.ProyectoAjustesRegNingunoPublico.T(ctx)
	case authz.VisPrivate:
		return textos.ProyectoAjustesRegTodosPrivados.T(ctx)
	}
	return ""
}

func projectsHref(org, slug, rest string) string { return "/" + org + "/" + slug + rest }

// visibilityText es el nombre de una visibilidad en el idioma de quien mira.
func visibilityText(ctx context.Context, v string) string {
	switch v {
	case authz.VisPublic:
		return textos.ComunPublico.T(ctx)
	case authz.VisInternal:
		return textos.ProyectoAjustesRegInterno.T(ctx)
	}
	return textos.ComunPrivado.T(ctx)
}

// grantEnded dice si el permiso ya dejó de servir en la organización.
func grantEnded(at time.Time) bool { return !at.After(time.Now()) }
