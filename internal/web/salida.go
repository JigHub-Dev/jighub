package web

import "net/http"

// Cómo se sale de jighub hacia un proveedor de identidad o de vuelta a una aplicación.
//
// La política de contenido dice form-action 'self', y Chromium la aplica también a las redirecciones que siguen al envío de un
// formulario: contestar a un POST con un 303 a otro origen no hace nada (solo un error en la consola). En vez de abrir la política,
// la salida deja de ser la respuesta directa al formulario: se contesta con una página propia que continúa sola (cabecera Refresh,
// que es una navegación nueva) y lleva el enlace por si el navegador no la sigue (un esquema propio de una app, por ejemplo).

// SalidaVM es esa página. No nombra ninguna organización.
type SalidaVM struct {
	AuthPage
	To string
}

// sendOut manda el navegador a `to`: con una redirección si la petición es un GET, con la página de salida si es un formulario.
// `to` sale de la configuración ya validada (el proveedor de la conexión, la dirección de retorno registrada), nunca de la petición.
func (s *Server) sendOut(w http.ResponseWriter, r *http.Request, to, title string) {
	if r.Method != http.MethodPost {
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	s.leavePage(w, r, to, title)
}

func (s *Server) leavePage(w http.ResponseWriter, r *http.Request, to, title string) {
	noStore(w)
	w.Header().Set("Refresh", "0;url="+to)
	s.render(w, r, http.StatusOK, salidaPage(SalidaVM{AuthPage: AuthPage{Title: title, Origin: s.origin}, To: to}))
}
