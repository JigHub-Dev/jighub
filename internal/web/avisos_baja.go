package web

import (
	"net/http"

	"jighub/internal/notify"
	"jighub/internal/store"
)

// Baja del correo de avisos sin iniciar sesión (docs/NOTIFICACIONES.md, «Baja»). El enlace lleva un token firmado que dice
// persona y categoría y solo sirve para apagarla. El GET pregunta y el POST aplica: los filtros de correo abren los enlaces
// antes que la persona, y el clic único de RFC 8058 es un POST sin cookie ni Origin.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET "+notify.UnsubscribePath, s.unsubscribeForm)
		g.HandleFunc("POST "+notify.UnsubscribePath, s.unsubscribeApply)
	})
}

// UnsubscribeKey es la clave de los enlaces de baja de esta instalación: la misma aunque se cambie JIGHUB_SECRET_KEY.
func (s *Server) UnsubscribeKey() []byte { return s.unsubDerived }

// SetUnsubscribe da la clave con la que se firman los enlaces de baja; sin ella ningún enlace vale.
func (s *Server) SetUnsubscribe(key []byte) { s.unsubKey = key }

// UnsubscribeVM es la página de la baja.
type UnsubscribeVM struct {
	Token  string
	Handle string
	Label  string // «respuestas», «todos los avisos»…
	Done   bool
}

// unsubscribeTarget valida el enlace; si no vale, ya respondió.
func (s *Server) unsubscribeTarget(w http.ResponseWriter, r *http.Request) (store.User, string, UnsubscribeVM, bool) {
	noStore(w)
	token := r.URL.Query().Get("t")
	id, category, ok := notify.ParseUnsubscribeToken(s.unsubKey, token)
	var u store.User
	if ok {
		var err error
		u, err = s.q.GetUser(r.Context(), id)
		ok = err == nil
	}
	if !ok {
		s.fail(w, r, http.StatusNotFound, "Este enlace de baja no vale", "Puede estar cortado. Lo que llega por correo se elige en Ajustes, Avisos.")
		return u, "", UnsubscribeVM{}, false
	}
	return u, category, UnsubscribeVM{Token: token, Handle: u.Handle, Label: notify.CategoryLabel(category)}, true
}

func (s *Server) unsubscribeForm(w http.ResponseWriter, r *http.Request) {
	if _, _, vm, ok := s.unsubscribeTarget(w, r); ok {
		s.render(w, r, http.StatusOK, unsubscribePage(vm))
	}
}

func (s *Server) unsubscribeApply(w http.ResponseWriter, r *http.Request) {
	u, category, vm, ok := s.unsubscribeTarget(w, r)
	if !ok {
		return
	}
	if err := notify.Unsubscribe(r.Context(), s.q, u.ID, category); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos darte de baja", err.Error())
		return
	}
	vm.Done = true
	s.render(w, r, http.StatusOK, unsubscribePage(vm))
}
