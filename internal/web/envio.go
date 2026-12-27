package web

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

// Un envío que no pasa no puede llevarse lo escrito. htmx sigue las redirecciones y cambia la página: a una escritura de htmx
// rechazada no se le redirige, se le contesta con un 4xx sin cuerpo y el motivo en una cabecera. La página (y lo escrito) se
// queda como está y web/src/js/envio.js enseña el motivo como texto.
const (
	noticeHeader = "X-Jighub-Aviso"   // el motivo, codificado como un segmento de ruta (decodeURIComponent)
	destHeader   = "X-Jighub-Destino" // a dónde habría llevado la respuesta
	rejectHeader = "X-Jighub-Rechazo" // marca interna de finish: nunca sale a una escritura de htmx

	noticeMax  = 600
	keptCookie = "jighub_conserva"
)

// Los motivos que se escriben fuera de aquí van en español y setNotice los pone en el idioma de quien envió.
var (
	originNotice  = textos.IssuesNAvisoOrigen.En(idioma.ES)
	sessionNotice = textos.IssuesNAvisoSesion.En(idioma.ES)
	noticeTexts   = map[string]idioma.Texto{originNotice: textos.IssuesNAvisoOrigen, sessionNotice: textos.IssuesNAvisoSesion}
)

// warnedOK son avisos que no son «ok» pero cuentan algo que sí se hizo: la página se vuelve a pintar como siempre.
var warnedOK = map[string]bool{
	"prop-pendiente": true, "issue-sin-acceso": true, "issue-cerrado-con-hijos": true,
	"lote-rel-parcial": true, "lote-rel-nada": true, "lote-rel-igual": true,
}

// conservado dice si el navegador envía por su cuenta un formulario del que guardó una copia (web/src/js/conserva.js): la
// respuesta le dice con una cookie si entró («si», la borra) o no («no», la repone).
func conservado(r *http.Request) bool {
	_, err := r.Cookie(keptCookie)
	return err == nil && r.Method == http.MethodPost && r.Header.Get("HX-Request") == ""
}

func entered(w http.ResponseWriter, value string) {
	w.Header().Add("Set-Cookie", (&http.Cookie{Name: "jighub_entro", Value: value, Path: "/", MaxAge: 60, SameSite: http.SameSiteLaxMode}).String())
	w.Header().Add("Set-Cookie", (&http.Cookie{Name: keptCookie, Path: "/", MaxAge: -1}).String())
}

// vuelveConMotivo dice si a este envío un fallo se le cuenta en la página de la que salió: un formulario con copia
// (conservado) o la respuesta de una fila de Inicio (desdeInicio).
func vuelveConMotivo(r *http.Request) bool {
	_, inicio := desdeInicio(r)
	return inicio || conservado(r)
}

// failKept es s.fail para vuelveConMotivo: en vez de una página de error vuelve a `to` con el motivo (quien venía de Inicio
// acaba en Inicio, ver vueltaWriter), y allí la copia que hubiera se repone.
func (s *Server) failKept(w http.ResponseWriter, r *http.Request, to string, status int, title, detail string) {
	if !vuelveConMotivo(r) {
		s.fail(w, r, status, title, detail)
		return
	}
	s.avisoSet(w, "peligro", strings.TrimSuffix(title, ".")+". "+detail)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// sessionCheck contesta si la sesión sigue antes de que el navegador salga de una página con algo escrito.
func (s *Server) sessionCheck(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	u, ok := s.currentUser(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	w.Header().Set("Jighub-Usuario", u.Handle)
	w.WriteHeader(http.StatusNoContent)
}

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /ajustes/sesion", s.sessionCheck)
	})
}

func htmxWrite(r *http.Request) bool {
	return r.Header.Get("HX-Request") != "" && r.Method != http.MethodGet && r.Method != http.MethodHead
}

// seMuestra pasa a 422 el 400 y el 409 de una página que htmx va a descartar: un formulario que vuelve pintado con su
// motivo se enseña así. Las páginas de error llevan el motivo en la cabecera y conservan su código, igual que los trozos.
func seMuestra(h http.Header, r *http.Request, status int) int {
	if (status == http.StatusBadRequest || status == http.StatusConflict) && (htmxWrite(r) || clickedInside(r)) &&
		r.Context().Value(ctxFragment{}) == nil && h.Get(noticeHeader) == "" {
		return http.StatusUnprocessableEntity
	}
	return status
}

// setNotice deja el motivo para una petición de htmx; a las demás no les añade nada.
func setNotice(w http.ResponseWriter, r *http.Request, msg string) {
	if r.Header.Get("HX-Request") == "" {
		return
	}
	if t, ok := noticeTexts[msg]; ok {
		msg = t.T(r.Context())
	}
	if runes := []rune(msg); len(runes) > noticeMax {
		msg = string(runes[:noticeMax]) + "…"
	}
	w.Header().Set(noticeHeader, url.PathEscape(msg))
}

// renderError pinta una página de error y, para htmx, repite en la cabecera qué pasó y qué hacer.
func (s *Server) renderError(w http.ResponseWriter, r *http.Request, vm vbase.ErrVM) {
	msg := strings.TrimSuffix(vm.Head, ".") + ". " + vm.Detail
	if htmxWrite(r) && (vm.Code == http.StatusInternalServerError || vm.Code == http.StatusBadGateway) {
		msg = strings.TrimSuffix(vm.Head, ".") + ". " + textos.IssuesNAvisoSinSaber.T(r.Context())
		if vm.RequestID != "" {
			msg += " " + textos.IssuesNIdFallo.T(r.Context()) + " " + vm.RequestID + "."
		}
	}
	setNotice(w, r, msg)
	s.render(w, r, vm.Code, vtrabajo.ErrorPage(vm))
}

// keepTyped convierte en 4xx las redirecciones con aviso de rechazo de una escritura de htmx.
func keepTyped(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		native := conservado(r)
		if !htmxWrite(r) && !native {
			next.ServeHTTP(w, r)
			return
		}
		next.ServeHTTP(&keepWriter{ResponseWriter: w, r: r, native: native}, r)
	})
}

type keepWriter struct {
	http.ResponseWriter
	r        *http.Request
	native   bool // envío del navegador con copia guardada (conservado)
	wrote    bool
	rejected bool
}

func (w *keepWriter) WriteHeader(code int) {
	if w.wrote || code < 200 {
		w.ResponseWriter.WriteHeader(code)
		return
	}
	w.wrote = true
	h := w.Header()
	marked := h.Get(rejectHeader) != ""
	h.Del(rejectHeader)
	redirect := code >= 300 && code < 400 && code != http.StatusNotModified
	if redirect && w.native {
		to := h.Get("Location")
		_, _, refused := rejection(w.r.Context(), h, marked)
		value := "si"
		if refused || strings.HasPrefix(to, "/entrar") || strings.HasPrefix(to, "/registro") || strings.HasPrefix(to, "/confirmar") {
			value = "no"
		}
		entered(w.ResponseWriter, value)
	} else if redirect {
		// Esta capa va por fuera de la que pone el idioma: aquí solo se sabe lo que pide el navegador.
		if msg, cookies, ok := rejection(idiomaDePeticion(w.r.Context(), http.Header{}, w.r), h, marked); ok {
			w.rejected = true
			h.Set(destHeader, h.Get("Location"))
			h.Del("Location")
			h.Del("Content-Type")
			h.Del("Content-Length")
			h.Del("Set-Cookie")
			for _, c := range cookies { // el aviso ya va en la cabecera: su cookie saldría otra vez en la página siguiente
				h.Add("Set-Cookie", c)
			}
			h.Set("Cache-Control", "no-store")
			setNotice(w.ResponseWriter, w.r, msg)
			code = http.StatusBadRequest
		}
	}
	w.ResponseWriter.WriteHeader(code)
}

// rejection lee el aviso que acompaña a una redirección y dice si es un rechazo; cookies son las demás que se conservan.
func rejection(ctx context.Context, h http.Header, marked bool) (msg string, cookies []string, ok bool) {
	for _, line := range h.Values("Set-Cookie") {
		c, err := http.ParseSetCookie(line)
		if err != nil {
			cookies = append(cookies, line)
			continue
		}
		switch {
		case c.Name == "jighub_flash" && c.MaxAge > 0:
			if f, found := flashTexts[c.Value]; found && f[0] != "ok" && !warnedOK[c.Value] {
				_, msg = textoAviso(ctx, c.Value)
				ok = true
				continue
			}
		case c.Name == flashCookie && c.MaxAge > 0:
			b, err := base64.RawURLEncoding.DecodeString(c.Value)
			kind, text, found := strings.Cut(string(b), "|")
			if err == nil && found && (marked || kind == "peligro") {
				msg, _, _ = strings.Cut(text, ui.FlashLinkSep)
				ok = true
				continue
			}
		}
		cookies = append(cookies, line)
	}
	return msg, cookies, ok
}

func (w *keepWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	if w.rejected {
		return len(b), nil
	}
	return w.ResponseWriter.Write(b)
}

// Unwrap y Flush: la conexión sigue al alcance de http.ResponseController.
func (w *keepWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *keepWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
