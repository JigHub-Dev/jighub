// Package onboarding es la puerta de entrada de un proyecto: crear uno nuevo, traerlo desde git con su historia, y archivarlo o
// borrarlo (docs/PROYECTOS.md). Habla con jigd solo por su protocolo (internal/jigd) y con git por el binario `git`.
package onboarding

import (
	"context"
	"fmt"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/nombres"
	"jighub/internal/scope"
	"jighub/internal/textos"
)

// MaxNameLen es el largo máximo del nombre corto de un proyecto (lo fija la base de jighub; jig admite hasta 128).
const MaxNameLen = 61

func invalid(format string, a ...any) error {
	return &accounts.Error{Kind: accounts.KindInvalid, Msg: fmt.Sprintf(format, a...)}
}

func conflict(format string, a ...any) error {
	return &accounts.Error{Kind: accounts.KindConflict, Msg: fmt.Sprintf(format, a...)}
}

func forbidden(msg string) error { return &accounts.Error{Kind: accounts.KindForbidden, Msg: msg} }

// ValidateName comprueba el nombre de un proyecto con las reglas de jig (letras, cifras, «-», «_» y «.», sin «:» ni empezar por «.») y
// las de jighub (hasta 61 caracteres, sin los reservados). Devuelve el nombre como se escribió, sin espacios alrededor, o un error
// que se le puede mostrar a la persona.
func ValidateName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	switch {
	case name == "":
		return "", invalidB(textos.EntregaCFaltaElNombre)
	case strings.Contains(name, ":"):
		return "", invalidB(textos.EntregaCNombreConDosPuntos)
	case strings.HasPrefix(name, "."):
		return "", invalidB(textos.EntregaCNombreConPunto)
	case len(name) > MaxNameLen:
		return "", invalidEntregaB(func(ctx context.Context) string { return textos.EntregaCNombreLargo.T(ctx, MaxNameLen) })
	case !scope.ValidProject(name) || !nombres.ValidProject(name):
		return "", invalidB(textos.EntregaCNombreCaracteres)
	case nombres.ReservedProject(name):
		return "", invalidEntregaB(func(ctx context.Context) string { return textos.EntregaCNombreReservado.T(ctx, name) })
	}
	return name, nil
}

// JigdName es el nombre del proyecto en jigd. En una instalación (single) es el nombre corto; en la nube, donde un jigd sirve a varios
// clientes, lleva delante la organización para que dos clientes no choquen ni se enteren de los proyectos del otro. En jig va la
// clave (en minúsculas): jig distingue mayúsculas y así no hay dos proyectos ni dos alcances.
func JigdName(cloud bool, orgSlug, slug string) string {
	if cloud {
		return orgSlug + "." + nombres.Key(slug)
	}
	return nombres.Key(slug)
}
