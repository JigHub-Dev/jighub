package vbase

import (
	"strings"
	"unicode"
)

// CopiasVM son los textos que el menú copia; vacío, no sale.
type CopiasVM struct {
	Markdown string // [ruta@N](enlace permanente)
	Ver      string // la orden de jh que lee lo que se mira
	Bajar    string // la que lo deja en la máquina de quien la pega
}

// rutaParaOrden dice si una ruta se puede pegar en una terminal: nada de controles ni de caracteres de formato, que enseñan una
// cosa y ejecutan otra. Una que empieza por «-» se leería como opción.
func RutaParaOrden(p string) bool {
	return !strings.HasPrefix(p, "-") && !strings.ContainsFunc(p, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

// palabraDeOrden es p como un solo argumento de la orden: entre comillas solo si hace falta.
func PalabraDeOrden(p string) string {
	simple := p != "" && !strings.ContainsFunc(p, func(r rune) bool {
		return !(unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("/._-+@,", r))
	})
	if simple {
		return p
	}
	return shellQuote(p)
}
