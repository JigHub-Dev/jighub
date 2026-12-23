package lockfile

// La licencia que un archivo de bloqueo escribe de cada paquete. Solo package-lock.json (versiones 2 y 3) y composer.lock la
// traen; no se pregunta a ningún registro de fuera.

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxLicense = 200

// license apunta la licencia de un paquete; la primera que se lee manda. Lo desmedido o con caracteres de control no entra.
func (b *builder) license(i int, text string) {
	text = strings.TrimSpace(text)
	if i < 0 || text == "" || len(text) > maxLicense || !utf8.ValidString(text) || strings.IndexFunc(text, unicode.IsControl) >= 0 {
		return
	}
	if b.entries[i].license == "" {
		b.entries[i].license = text
	}
}

// npmLicense es el campo «license» de package-lock.json: una cadena, o el objeto {"type": …} de los paquetes viejos.
func npmLicense(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case map[string]any:
		s, _ := x["type"].(string)
		return s
	}
	return ""
}
