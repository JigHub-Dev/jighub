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
	"jighub/internal/salud"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /admin/avisos", s.adminOnly(s.adminAlerts))
		g.HandleFunc("POST /admin/avisos/{key}", s.adminOnly(s.adminAlertSave))
	})
}

// AdminAlertsVM es la página de avisos de la instalación.
type AdminAlertsVM struct {
	Page
	Alerts   []salud.Aviso
	Channels []string
	Failed   string // la clave cuyo cambio no se guardó
	Error    string // y por qué
}

// alertSummary dice en una línea cómo avisa una comprobación.
func alertSummary(a salud.Aviso) string {
	var by []string
	if a.Correo {
		to := "quien administra"
		if len(a.Para) > 0 {
			to = strings.Join(a.Para, ", ")
		}
		by = append(by, "correo a "+to)
	}
	if a.Webhook {
		by = append(by, "webhook")
	}
	out := "no avisa"
	if len(by) > 0 {
		out = strings.Join(by, " y ")
	}
	if a.Hasta != nil {
		out += ", silenciada hasta el " + a.Hasta.Format("2006-01-02 15:04") + " UTC"
	}
	return out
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
	s.render(w, r, status, adminAlertsPage(AdminAlertsVM{Page: s.adminPage(w, r, u, "Avisos", "Avisos"), Alerts: list,
		Channels: s.vigia.Canales(), Failed: failed, Error: why}))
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
			s.renderAdminAlerts(w, r, u, http.StatusBadRequest, key, "Las horas de silencio son un número.")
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
		s.renderAdminAlerts(w, r, u, http.StatusBadRequest, key, bad.Error())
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
