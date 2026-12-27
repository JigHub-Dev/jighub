package api

import (
	"net/http"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// noGreenYet es el texto de las pantallas para una punta en rojo que nunca tuvo verde (jigd.NeverGreen), en el idioma en que
// quien llama lee sus mensajes: el de su cuenta; si no eligió, el que pida con Accept-Language.
func (a *API) noGreenYet(r *http.Request, c caller) string {
	lang := a.LanguageOf(r.Context(), c.actor.ID, r.Header.Get("Accept-Language"))
	return textos.SinVerdeTodavia.T(idioma.Con(r.Context(), string(lang)))
}
