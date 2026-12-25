package vbase

import (
	"jighub/internal/tokens"
)

const ExposedPath = "/ajustes/hallados"

// ExposedVM es la pantalla de secretos a la vista.
type ExposedVM struct {
	Page      Page
	Items     []tokens.Exposed
	Truncated bool // hay más de los que salen
}

// exposedKind dice qué es cada credencial.
func exposedKind(kind string) string {
	switch kind {
	case tokens.CredGrant:
		return "Autorización"
	case tokens.CredScim:
		return "Token de SCIM"
	case tokens.CredClientSecret:
		return "Secreto de aplicación"
	case tokens.CredInvite:
		return "Enlace de invitación"
	}
	return "Token"
}

func exposedTitle(x tokens.Exposed) string {
	title := exposedKind(x.Kind)
	if x.Name != "" {
		title += " «" + x.Name + "»"
	}
	if x.Holder != "" {
		title += " de @" + x.Holder
	}
	return title
}
