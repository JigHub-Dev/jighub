package web

// Que ningún rechazo sea un callejón para quien usa un navegador: en vez de una línea de texto suelto, la página de error con
// sus salidas; y si la sesión terminó, se dice al mandar a entrar. A un programa se le sigue contestando como siempre.

import (
	"bytes"
	"net/http"
	"strings"

	"jighub/internal/auth"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vtrabajo"
)

func fromBrowser(r *http.Request) bool {
	return r.Header.Get("HX-Request") != "" || strings.Contains(r.Header.Get("Accept"), "text/html")
}

// statusOnly recoge el código y las cabeceras con que el mux de Go rechazaría una petición, sin su texto.
type statusOnly struct {
	header http.Header
	code   int
}

func (w *statusOnly) Header() http.Header         { return w.header }
func (w *statusOnly) WriteHeader(code int)        { w.code = code }
func (w *statusOnly) Write(b []byte) (int, error) { return len(b), nil }

// unroutedSubmit pinta el 404 o el 405 de un envío de navegador que ninguna ruta atiende. Sale solo de las rutas registradas:
// no mira datos, así que no dice si algo existe o se puede ver.
func (s *Server) unroutedSubmit(w http.ResponseWriter, r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	if !fromBrowser(r) || machinePath(r.URL.Path) {
		return false
	}
	h, pattern := s.muxFor(r).Handler(r)
	if pattern != "" {
		return false
	}
	got := statusOnly{header: http.Header{}, code: http.StatusNotFound}
	h.ServeHTTP(&got, r)
	ctx := r.Context()
	head, detail := textos.ProyectoVariosNoEncontramosPagina.T(ctx), textos.ProyectoVariosRevisaDireccion.T(ctx)
	if got.code == http.StatusMethodNotAllowed {
		w.Header().Set("Allow", got.header.Get("Allow"))
		head, detail = textos.ErroresSalidaNoAdmite.T(ctx), textos.ErroresSalidaNoAdmiteQue.T(ctx)
	}
	refuseEarly(w, r, got.code, head, detail, head)
	return true
}

// refuseOrigin es el 403 de un envío que no viene de esta página. A htmx y a un programa, la línea de siempre; a un
// formulario del navegador, la página con «Volver».
func refuseOrigin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	setNotice(w, r, originNotice)
	plain := textos.ProyectoVariosOrigenNoPermitido.T(ctx)
	if r.Header.Get("HX-Request") == "" && strings.Contains(r.Header.Get("Accept"), "text/html") {
		var body bytes.Buffer
		vm := unreadSessionError(r, http.StatusForbidden, textos.ErroresSalidaOrigen.T(ctx), textos.IssuesNAvisoOrigen.T(ctx))
		if vtrabajo.ErrorPage(vm).Render(ctx, &body) == nil {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write(body.Bytes())
			return
		}
	}
	http.Error(w, plain, http.StatusForbidden)
}

// sessionEnded avisa en «Entrar» a quien traía una sesión que ya no vale; sin galleta de sesión no dice nada, ni a lo que una
// página abierta pide por su cuenta.
func (s *Server) sessionEnded(w http.ResponseWriter, r *http.Request) {
	read := r.Method == http.MethodGet || r.Method == http.MethodHead
	if _, err := r.Cookie(auth.CookieName); err != nil || esPrecarga(r) || read && !paginaEntera(r) {
		return
	}
	if _, ok := s.currentUser(r); ok {
		return
	}
	msg := textos.ErroresSalidaSesion
	if !read {
		msg = textos.ErroresSalidaSesionEnvio
	}
	s.avisoSet(w, "aviso", msg.T(r.Context()))
}
