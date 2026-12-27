package web

import (
	"net/http"

	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vcuentas"
)

// Baja del correo de avisos sin iniciar sesión (docs/NOTIFICACIONES.md, «Baja»). El enlace lleva un token firmado que dice
// persona y categoría y solo sirve para apagarla. El GET pregunta y el POST aplica: los filtros de correo abren los enlaces
// antes que la persona, y el clic único de RFC 8058 es un POST sin cookie ni Origin.

// categoryTexts es notify.CategoryLabel en los dos idiomas.
var categoryTexts = map[string]idioma.Texto{
	notify.CatMention: textos.CuentasDatosCatMenciones,
	notify.CatReply:   textos.CuentasDatosCatRespuestas,
	notify.CatReview:  textos.CuentasDatosCatRevisiones,
	notify.CatMerge:   textos.CuentasDatosCatUniones,
	notify.CatInvite:  textos.CuentasDatosCatInvitaciones,
	notify.CatExpiry:  textos.CuentasDatosCatCaducan,
	notify.CatFollow:  textos.CuentasDatosCatSeguimiento,
	notify.CatProject: textos.CuentasDatosCatOperacion,
	notify.CatDigest:  textos.CuentasDatosCatResumenes,
	notify.CatToday:   textos.CuentasDatosCatHoy,
	notify.CatAll:     textos.CuentasDatosCatTodos,
}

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

// unsubscribeTarget valida el enlace; si no vale, ya respondió.
func (s *Server) unsubscribeTarget(w http.ResponseWriter, r *http.Request) (store.User, string, vcuentas.UnsubscribeVM, bool) {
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
		s.fail(w, r, http.StatusNotFound, textos.CuentasDatosBajaNoVale.T(r.Context()), textos.CuentasDatosBajaCortado.T(r.Context()))
		return u, "", vcuentas.UnsubscribeVM{}, false
	}
	label := notify.CategoryLabel(r.Context(), category)
	if t, known := categoryTexts[category]; known {
		label = t.T(r.Context())
	}
	return u, category, vcuentas.UnsubscribeVM{Token: token, Handle: u.Handle, Label: label}, true
}

func (s *Server) unsubscribeForm(w http.ResponseWriter, r *http.Request) {
	if _, _, vm, ok := s.unsubscribeTarget(w, r); ok {
		s.render(w, r, http.StatusOK, vcuentas.UnsubscribePage(vm))
	}
}

func (s *Server) unsubscribeApply(w http.ResponseWriter, r *http.Request) {
	u, category, vm, ok := s.unsubscribeTarget(w, r)
	if !ok {
		return
	}
	if err := notify.Unsubscribe(r.Context(), s.q, u.ID, category); err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasDatosNoDarBaja.T(r.Context()), err.Error())
		return
	}
	vm.Done = true
	s.render(w, r, http.StatusOK, vcuentas.UnsubscribePage(vm))
}
