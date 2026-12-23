package codeowners

import "strings"

// Pattern es un patrón suelto, con la sintaxis de una línea de CODEOWNERS, para las reglas por ruta que no son de responsables.
// ok es falso si no se puede leer o pasa de los topes.
func Pattern(p string) (match func(path string) bool, ok bool) {
	if len(p) > maxPattern || strings.Count(p, "*")+strings.Count(p, "?") > maxStars {
		return nil, false
	}
	r := Rule{Pattern: p}
	if !r.compile() {
		return nil, false
	}
	return func(path string) bool { return r.matches(strings.TrimPrefix(path, "/")) }, true
}
