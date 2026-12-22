package md

import "strings"

const schemeMediaPrefix = "(prefers-color-scheme: "

// ForTheme adapta los `<picture>` de un README al tema que la persona eligió en jighub ("claro" u "oscuro"): la fuente de ese
// esquema pasa a valer siempre y la del otro nunca. Con cualquier otro valor (sistema) el HTML queda como está. Las fuentes las
// marca html.go.
func ForTheme(out, theme string) string {
	var forced string
	switch theme {
	case "claro":
		forced = "light"
	case "oscuro":
		forced = "dark"
	default:
		return out
	}
	if !strings.Contains(out, "data-esquema=") {
		return out
	}
	for _, scheme := range []string{"dark", "light"} {
		media := "not all"
		if scheme == forced {
			media = "all"
		}
		// El par lo escribe solo html.go: en texto y atributos de una persona las comillas salen escapadas.
		mark := `" data-esquema="` + scheme + `"`
		out = strings.ReplaceAll(out, `media="`+schemeMediaPrefix+scheme+")"+mark, `media="`+media+mark)
	}
	return out
}
