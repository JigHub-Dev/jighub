package api

// En qué idioma lee sus errores quien llama: el de su cuenta; sin elegir o sin token, el que pida con Accept-Language; si no
// dice nada, español, que es el de la API.

import (
	"context"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// askedLanguage es lo que pide la petición; nil si no dice nada.
func askedLanguage(r *http.Request) func() idioma.Lengua {
	accept := r.Header.Get("Accept-Language")
	if accept == "" {
		return nil
	}
	return func() idioma.Lengua { return idioma.DelNavegador("", accept) }
}

// rememberLanguage deja en la respuesta cómo saber el idioma de la cuenta. Solo se lee si hay un error que escribir.
func (a *API) rememberLanguage(w http.ResponseWriter, r *http.Request, c caller) {
	b, ok := w.(*bufWriter)
	if !ok || c.actor.IsAnonymous() {
		return
	}
	accept, ctx, id := r.Header.Get("Accept-Language"), context.WithoutCancel(r.Context()), c.actor.ID
	b.lang = func() idioma.Lengua { return a.LanguageOf(ctx, id, accept) }
}

// LanguageOf es en qué idioma lee sus errores la cuenta id: el que eligió; si no, el que pida accept (la cabecera
// Accept-Language); si no, español.
func (a *API) LanguageOf(ctx context.Context, id uuid.UUID, accept string) idioma.Lengua {
	if u, err := a.d.Q.GetUser(ctx, id); err == nil {
		if l, chosen := idioma.Leer(u.Language); chosen {
			return l
		}
	}
	if accept == "" {
		return idioma.ES
	}
	return idioma.DelNavegador("", accept)
}

// translated es el mensaje en el idioma de quien llama. base es el mensaje de la ruta y msg el que iba a salir, con sus pistas:
// en inglés se dice el de la ruta (los datos del fallo siguen en `details`), salvo que msg lo haya cambiado entero.
func translated(w http.ResponseWriter, status int, base, msg string) string {
	b, ok := w.(*bufWriter)
	if !ok || b.lang == nil {
		return msg
	}
	l := b.lang()
	if msg != base { // con sus pistas, si se reconocen todas
		if out, ok := textos.MensajeAPI(l, 0, msg); ok {
			return out
		}
		// Una pista puede haber quitado el punto final; si el mensaje es otro del todo, se deja.
		if !strings.HasPrefix(msg, strings.TrimSuffix(base, ".")) {
			return msg
		}
	}
	if out, ok := textos.MensajeAPI(l, status, base); ok {
		return out
	}
	return msg
}

// said es msg, que sale sin pasar por fail (el resultado de un lote), en el idioma de quien llama.
func said(w http.ResponseWriter, msg string) string { return translated(w, 0, msg, msg) }

// saidAll es said sobre una lista, en el sitio.
func saidAll(w http.ResponseWriter, list []string) {
	for i := range list {
		list[i] = said(w, list[i])
	}
}
