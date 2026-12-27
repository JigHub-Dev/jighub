package web

import (
	"net/http"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// apiSpoken es un error que la puerta contesta a un programa: como en la API, en inglés si lo pide Accept-Language y si no
// como está escrito.
func apiSpoken(r *http.Request, status int, msg string) string {
	accept := r.Header.Get("Accept-Language")
	if accept == "" {
		return msg
	}
	if out, ok := textos.MensajeAPI(idioma.DelNavegador("", accept), status, msg); ok {
		return out
	}
	return msg
}
