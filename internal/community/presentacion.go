package community

import (
	"net/url"
	"strings"
	"unicode/utf8"
)

// PresentationDescMax es el largo de la descripción corta de un proyecto.
const PresentationDescMax = 300

// PresentationFault dice qué campo de la presentación de un proyecto no vale, con la frase que se le enseña a quien la escribe.
// Vacío: la descripción y la dirección valen. Los temas se comprueban con NormalizeTopics.
func PresentationFault(description, homepage string) string {
	if utf8.RuneCountInString(description) > PresentationDescMax {
		return "La descripción es corta: hasta 300 caracteres."
	}
	if homepage != "" {
		u, err := url.Parse(homepage)
		if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || len(homepage) > 200 || strings.ContainsAny(homepage, " \t\r\n") {
			return "La dirección web debe empezar por https:// o http://."
		}
	}
	return ""
}
