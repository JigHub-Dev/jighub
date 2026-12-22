package accounts

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"jighub/internal/md"
	"jighub/internal/store"
)

// Nombres que se hacen pasar por jighub, su soporte o su administración. Se compara por palabra, nunca por trozo: «Adminson» o
// «Soportelli» son apellidos. Solo se aplica a nombres nuevos de personas, agentes y organizaciones (no a proyectos ni equipos);
// lo ya creado no se toca, y quien administra la instalación puede usarlos para sus organizaciones y agentes.

var (
	brandWords = []string{"jighub", "jigd"}
	roleWords  = []string{"soporte", "support", "admin", "admins", "administrador", "administradora", "administrator",
		"administracion", "administration"}
)

// impostorWords son los esqueletos de esas palabras, sueltas o pegadas a la marca («jighubsoporte», «soportejighub»).
var impostorWords = func() map[string]bool {
	m := skeletonSet(brandWords, roleWords)
	for _, b := range brandWords {
		for _, r := range roleWords {
			m[Skeleton(b+r)], m[Skeleton(r+b)] = true, true
		}
	}
	return m
}()

// Impersonates dice si alguna palabra del nombre (corto o visible) es «jighub», «soporte», «admin» o parecida, también con
// cifras detrás («admin2») o con letras que se confunden («adm1n», «аdmin» en cirílico).
func Impersonates(name string) bool {
	name, _ = md.CopyableText(name) // lo que no se ve no parte la palabra
	words := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !unicode.IsMark(r)
	})
	previous := ""
	for _, w := range words {
		w = accentFold.Replace(w)
		if reading, _, ok := asciiReading(w, false); ok {
			w = reading
		}
		for _, v := range []string{w, strings.TrimRight(w, "0123456789")} {
			if impostorWords[Skeleton(v)] {
				return true
			}
		}
		if previous != "" && Skeleton(previous+w) == Skeleton("jighub") { // «jig hub», «jig-hub»
			return true
		}
		previous = w
	}
	return false
}

func impersonationError(name string) error {
	return &Error{Kind: KindInvalid, Reason: HandleReserved, Msg: fmt.Sprintf("El nombre «%s» parece de jighub, de su soporte o de su administración. Elige otro.", name)}
}

// CheckAccountName es CheckVisibleName para el nombre visible nuevo de una persona, un agente o una organización: además no
// puede hacerse pasar por jighub.
func CheckAccountName(ctx context.Context, q store.Querier, name string, own ...string) error {
	if Impersonates(name) {
		return impersonationError(name)
	}
	return CheckVisibleName(ctx, q, name, own...)
}
