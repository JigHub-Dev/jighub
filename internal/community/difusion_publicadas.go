package community

import (
	"context"

	"jighub/internal/textos"
)

// Las insignias que una persona publica a mano (internal/analysis/insignias.go): cobertura, propuestas abiertas y, en un
// proyecto que no se ve sin cuenta, el verde del tronco.

// PublishedShield es el texto para pegar de una de ellas. base es la dirección pública del proyecto, sin barra final; key, la
// clave de insignias si el proyecto no es público (vacía, sin ella). Ok falso si badge no es una de las tres.
func PublishedShield(base, name, badge, key string) (ReadmeShield, bool) {
	return PublishedShieldIn(enEspanol, base, name, badge, key)
}

// PublishedShieldIn es PublishedShield en el idioma de ctx.
func PublishedShieldIn(ctx context.Context, base, name, badge, key string) (ReadmeShield, bool) {
	var title, image, link string
	switch badge {
	case "cobertura":
		title, image, link = textos.ComunidadDominioEscudoCobertura.T(ctx, name), "cobertura.svg", "/analisis"
	case "propuestas":
		title, image, link = textos.ComunidadDominioEscudoPropuestas.T(ctx, name), "propuestas.svg", "/propuestas"
	case "verde":
		title, image, link = textos.ComunidadDominioEscudoTronco.T(ctx, name), "verde.svg", "/tronco"
	default:
		return ReadmeShield{}, false
	}
	url := base + "/insignia/" + image
	if key != "" {
		url += "?clave=" + key
	}
	return shield(badge, title, url, base+link), true
}
