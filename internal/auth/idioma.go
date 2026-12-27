package auth

import (
	"context"

	"jighub/internal/idioma"
	"jighub/internal/store"
)

// recordarIdioma deja en la cuenta recién creada el idioma en que la persona la estaba viendo: el correo y los avisos se
// escriben sin su navegador delante. Solo lo llama un alta; la de la terminal no tiene a nadie mirando y queda sin elegir, y la
// de SCIM no lo llama, porque su petición es del directorio y no de la persona.
func recordarIdioma(ctx context.Context, q *store.Queries, u *store.User) error {
	l, ok := idioma.DeLaPeticion(ctx)
	if !ok {
		return nil
	}
	u.Language = string(l)
	return q.SetUserLanguage(ctx, store.SetUserLanguageParams{ID: u.ID, Language: u.Language})
}
