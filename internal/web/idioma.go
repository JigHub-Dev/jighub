package web

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// idiomaDePeticion deja en el contexto el idioma que pide el navegador; lo elegido en la cuenta lo añade currentUser. La
// misma dirección da páginas distintas según quién la pide, así que ninguna caché puede servir una sin mirar esas cabeceras.
func idiomaDePeticion(ctx context.Context, h http.Header, r *http.Request) context.Context {
	if strings.HasPrefix(r.URL.Path, "/static/") {
		return ctx
	}
	h.Add("Vary", "Accept-Language, Cookie")
	var cookie string
	if c, err := r.Cookie(idioma.Cookie); err == nil {
		cookie = c.Value
	}
	return idioma.ConPeticion(ctx, idioma.DelNavegador(cookie, r.Header.Get("Accept-Language")))
}

// elegirIdioma guarda el idioma elegido en el selector: en este navegador y, con sesión, en la cuenta, que es lo que siguen
// los demás navegadores y el correo.
func (s *Server) elegirIdioma(w http.ResponseWriter, r *http.Request) {
	l, ok := idioma.Leer(r.PostFormValue("idioma"))
	if !ok {
		s.fail(w, r, http.StatusBadRequest, textos.ErrorWebIdioma.T(r.Context()), textos.ErrorWebIdiomaDetalle.T(r.Context()))
		return
	}
	http.SetCookie(w, &http.Cookie{Name: idioma.Cookie, Value: string(l), Path: "/", MaxAge: 365 * 24 * 3600, HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode})
	if u, ok := s.currentUser(r); ok {
		if err := s.q.SetUserLanguage(r.Context(), store.SetUserLanguageParams{ID: u.ID, Language: string(l)}); err != nil {
			slog.ErrorContext(r.Context(), "idioma de la cuenta", "error", err)
		}
	}
	http.Redirect(w, r, volverDeIdioma(r), http.StatusSeeOther)
}

// volverDeIdioma es la página desde la que se cambió el idioma, si es de esta web.
func volverDeIdioma(r *http.Request) string {
	if ref, err := url.Parse(r.Referer()); err == nil && ref.Host == r.Host && vbase.SafeReturn(ref.RequestURI()) {
		return ref.RequestURI()
	}
	return "/"
}
