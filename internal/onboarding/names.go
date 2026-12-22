// Package onboarding es la puerta de entrada de un proyecto: crear uno nuevo, traerlo desde git con su historia, y archivarlo o
// borrarlo (docs/PROYECTOS.md). Habla con jigd solo por su protocolo (internal/jigd) y con git por el binario `git`.
package onboarding

import (
	"fmt"
	"regexp"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/scope"
)

// MaxNameLen es el largo máximo del nombre corto de un proyecto (lo fija la base de jighub; jig admite hasta 128).
const MaxNameLen = 61

var slugRe = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,60}$`)

func invalid(format string, a ...any) error {
	return &accounts.Error{Kind: accounts.KindInvalid, Msg: fmt.Sprintf(format, a...)}
}

func conflict(format string, a ...any) error {
	return &accounts.Error{Kind: accounts.KindConflict, Msg: fmt.Sprintf(format, a...)}
}

func forbidden(msg string) error { return &accounts.Error{Kind: accounts.KindForbidden, Msg: msg} }

// ValidateName comprueba el nombre de un proyecto con las reglas de jig (letras, cifras, «-», «_» y «.», sin «:» ni empezar por «.») y
// las de jighub (minúsculas, hasta 61 caracteres). Devuelve el nombre ya limpio, o un error que se le puede mostrar a la persona.
func ValidateName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	switch {
	case name == "":
		return "", invalid("Falta el nombre del proyecto.")
	case strings.Contains(name, ":"):
		return "", invalid("El nombre no puede llevar «:»: jig lo usa para separar el proyecto en los permisos.")
	case strings.HasPrefix(name, "."):
		return "", invalid("El nombre no puede empezar por punto.")
	case len(name) > MaxNameLen:
		return "", invalid("El nombre admite hasta %d caracteres.", MaxNameLen)
	case strings.ToLower(name) != name:
		return "", invalid("Usa minúsculas: «%s» sería «%s». Así el nombre no cambia entre sistemas de archivos que no distinguen mayúsculas.", name, strings.ToLower(name))
	case !scope.ValidProject(name) || !slugRe.MatchString(name):
		return "", invalid("El nombre usa letras minúsculas sin acentos, números, punto, guion y guion bajo, y empieza por letra o número.")
	}
	return name, nil
}

// Suggest propone un nombre válido a partir de un título o de la dirección de un repositorio («Mi Proyecto Ñandú» → «mi-proyecto-andu»).
func Suggest(text string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(text)) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case r == '.' || r == '_':
			if b.Len() > 0 {
				b.WriteRune(r)
				dash = false
			}
		default:
			if folded, ok := fold[r]; ok {
				b.WriteString(folded)
				dash = false
			} else if b.Len() > 0 && !dash {
				b.WriteByte('-')
				dash = true
			}
		}
	}
	out := strings.Trim(b.String(), "-._")
	if len(out) > MaxNameLen {
		out = strings.Trim(out[:MaxNameLen], "-._")
	}
	return out
}

var fold = map[rune]string{'á': "a", 'à': "a", 'ä': "a", 'â': "a", 'é': "e", 'è': "e", 'ë': "e", 'ê': "e", 'í': "i", 'ì': "i", 'ï': "i",
	'î': "i", 'ó': "o", 'ò': "o", 'ö': "o", 'ô': "o", 'ú': "u", 'ù': "u", 'ü': "u", 'û': "u", 'ñ': "n", 'ç': "c"}

// JigdName es el nombre del proyecto en jigd. En una instalación (single) es el nombre corto; en la nube, donde un jigd sirve a varios
// clientes, lleva delante la organización para que dos clientes no choquen ni se enteren de los proyectos del otro.
func JigdName(cloud bool, orgSlug, slug string) string {
	if cloud {
		return orgSlug + "." + slug
	}
	return slug
}
