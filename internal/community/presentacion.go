package community

import (
	"context"
	"net/url"
	"strings"
	"unicode/utf8"

	"jighub/internal/textos"
)

// PresentationDescMax es el largo de la descripción corta de un proyecto.
const PresentationDescMax = 300

// PresentationFault dice qué campo de la presentación de un proyecto no vale, con la frase que se le enseña a quien la escribe.
// Vacío: la descripción y la dirección valen. Los temas se comprueban con NormalizeTopics.
func PresentationFault(description, homepage string) string {
	return PresentationFaultIn(enEspanol, description, homepage)
}

// PresentationFaultIn es PresentationFault en el idioma de ctx.
func PresentationFaultIn(ctx context.Context, description, homepage string) string {
	if utf8.RuneCountInString(description) > PresentationDescMax {
		return textos.ComunidadDominioDescripcionCorta.T(ctx)
	}
	if homepage != "" {
		u, err := url.Parse(homepage)
		if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || len(homepage) > 200 || strings.ContainsAny(homepage, " \t\r\n") {
			return textos.ComunidadDominioDireccionWeb.T(ctx)
		}
	}
	return ""
}
