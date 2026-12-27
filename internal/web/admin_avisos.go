package web

// «Qué avisa y a quién» (`/admin/avisos`): el formulario de internal/salud/preferencias.go, lo mismo que la API, jh y
// «jighub admin alertas».

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/salud"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /admin/avisos", s.adminOnly(s.adminAlerts))
		g.HandleFunc("POST /admin/avisos/{key}", s.adminOnly(s.adminAlertSave))
	})
}

func (s *Server) adminAlerts(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	s.renderAdminAlerts(w, r, u, http.StatusOK, "", "")
}

func (s *Server) renderAdminAlerts(w http.ResponseWriter, r *http.Request, u store.User, status int, failed, why string) {
	if s.vigia == nil {
		s.notFound(w, r)
		return
	}
	list, err := s.vigia.Avisos(r.Context())
	if err != nil {
		s.adminFail(w, r, err)
		return
	}
	s.render(w, r, status, vadmin.AdminAlertsPage(vadmin.AdminAlertsVM{Page: s.adminPage(w, r, u, textos.OrgAAlerts.T(r.Context()), textos.OrgAAlerts.T(r.Context())), Alerts: list,
		Channels: s.vigia.CanalesIn(r.Context()), Failed: failed, Error: why}))
}

func (s *Server) adminAlertSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	if s.vigia == nil {
		s.notFound(w, r)
		return
	}
	key := r.PathValue("key")
	mail, hook := r.PostFormValue("correo") == "1", r.PostFormValue("webhook") == "1"
	to := strings.FieldsFunc(r.PostFormValue("para"), func(c rune) bool { return c == ',' || c == ' ' })
	change := salud.Cambio{Correo: &mail, Webhook: &hook, Para: &to}
	if v := strings.TrimSpace(r.PostFormValue("horas")); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			s.renderAdminAlerts(w, r, u, http.StatusBadRequest, key, textos.OrgAMuteHoursNumber.T(r.Context()))
			return
		}
		change.Horas = &n
	}
	_, err := s.vigia.CambiarAviso(r.Context(), key, change, &u.ID)
	var bad salud.ErrPreferencia
	switch {
	case errors.Is(err, salud.ErrComprobacion):
		s.notFound(w, r)
		return
	case errors.As(err, &bad):
		s.renderAdminAlerts(w, r, u, http.StatusBadRequest, key, idioma.Mensaje(r.Context(), bad))
		return
	case err != nil:
		s.adminFail(w, r, err)
		return
	}
	ev := audit.Event{Action: audit.HealthAlertsChanged, ResourceKind: "instance", ResourceID: "avisos", IP: c.IP,
		Detail: map[string]any{"comprobacion": key, "origen": "web"}}
	if err := audit.Write(r.Context(), s.q, ev.By(c.Actor)); err != nil {
		s.logErr(r, err)
	}
	http.Redirect(w, r, "/admin/avisos", http.StatusSeeOther)
}
