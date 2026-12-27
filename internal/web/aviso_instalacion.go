package web

import (
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/aviso"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
)

// El aviso de la instalación: se escribe en /admin/aviso, se enseña arriba de las páginas entre su inicio y su fin, y cada
// navegador puede cerrarlo. Cerrarlo deja una cookie con el identificador del aviso y nada de quién lo cerró.

func init() {
	reserved["aviso-instalacion"] = true
	rlsNone["aviso-instalacion"] = true // cerrar el aviso no lee ni escribe en la base
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("POST "+vbase.AnnounceDismissPath, s.dismissAnnouncement)
		g.HandleFunc("GET "+vbase.AnnounceAdminPath, s.adminOnly(s.adminAnnouncement))
		g.HandleFunc("POST "+vbase.AnnounceAdminPath, s.adminOnly(s.publishAnnouncement))
		g.HandleFunc("POST "+vbase.AnnounceAdminPath+"/quitar", s.adminOnly(s.withdrawAnnouncement))
	})
}

// withAnnouncement deja en el contexto de la página el aviso que toca, salvo que este navegador ya lo haya cerrado.
func (s *Server) withAnnouncement(r *http.Request) *http.Request {
	a, ok := s.announcements.Current()
	if !ok {
		return r
	}
	if c, err := r.Cookie(vbase.AnnounceCookie); err == nil && c.Value == a.ID.String() {
		return r
	}
	v := ui.Announcement{ID: a.ID.String(), Text: a.Text, Action: vbase.AnnounceDismissPath}
	if a.StatusLink {
		v.Href = vbase.StatusPath
	}
	return r.WithContext(ui.WithAnnouncement(r.Context(), v))
}

// dismissAnnouncement cierra el aviso para este navegador, con o sin sesión.
func (s *Server) dismissAnnouncement(w http.ResponseWriter, r *http.Request) {
	if !s.formOrFail(w, r) {
		return
	}
	// Solo un identificador bien formado llega a la cookie.
	if id, err := uuid.Parse(r.PostFormValue("id")); err == nil {
		// La cookie dura lo que el aviso. Si ya no es el que está a la vista, un día basta.
		keep := 24 * time.Hour
		if a, ok := s.announcements.Current(); ok && a.ID == id {
			keep = time.Until(a.Ends) + time.Minute
		}
		http.SetCookie(w, &http.Cookie{Name: vbase.AnnounceCookie, Value: id.String(), Path: "/", MaxAge: int(keep / time.Second),
			HttpOnly: true, Secure: s.cfg.Secure(), SameSite: http.SameSiteLaxMode})
	}
	if r.Header.Get("HX-Request") != "" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusOK) // sin cuerpo: htmx quita la franja
		return
	}
	http.Redirect(w, r, s.refererPath(r, "/"), http.StatusSeeOther)
}

func announceTime(t time.Time) string { return t.UTC().Format(vbase.AnnounceInput) }

func (s *Server) adminAnnouncement(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	// Lo que se administra se lee al momento, no de la memoria.
	a, found, err := aviso.Read(r.Context(), s.pool)
	var incidents []aviso.Incident
	if err == nil {
		incidents, err = aviso.Incidents(r.Context(), s.pool)
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "administración: aviso de la instalación", "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.OrgBNoLeerAviso.T(r.Context()), textos.OrgBFalloRegistro.T(r.Context()))
		return
	}
	vm := vadmin.AnnouncementAdminVM{Page: s.adminPage(w, r, u, textos.OrgBAviso.T(r.Context()), textos.OrgBAviso.T(r.Context())), Incidents: incidents}
	if found {
		now := time.Now()
		vm.Current, vm.State = &a, textos.OrgBAlaVista.T(r.Context())
		switch {
		case now.Before(a.Starts):
			vm.State = textos.OrgBProgramado.T(r.Context())
		case !a.ActiveAt(now):
			vm.State = textos.OrgBTerminado.T(r.Context())
		}
		vm.Text = a.Text
		if a.ActiveAt(now) || now.Before(a.Starts) {
			vm.Starts, vm.Ends = announceTime(a.Starts), announceTime(a.Ends)
		}
		if a.Incident != nil {
			vm.IncidentChosen = a.Incident.String()
			for _, in := range incidents {
				if in.ID == *a.Incident {
					vm.IncidentTitle = in.Title
				}
			}
		}
	}
	s.render(w, r, http.StatusOK, vadmin.AdminAnnouncementPage(vm))
}

// parseAnnounceTime lee un campo de fecha y hora en UTC; vacío es el cero.
func parseAnnounceTime(v string) (time.Time, bool) {
	if v == "" {
		return time.Time{}, true
	}
	for _, layout := range []string{vbase.AnnounceInput, vbase.AnnounceInput + ":05"} {
		if t, err := time.ParseInLocation(layout, v, time.UTC); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func (s *Server) announcementDone(w http.ResponseWriter, r *http.Request, err error, msg string) {
	s.announcements.Invalidate()
	s.finish(w, r, vbase.AnnounceAdminPath, err, msg)
}

func (s *Server) publishAnnouncement(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	if !s.formOrFail(w, r) {
		return
	}
	starts, ok1 := parseAnnounceTime(formVal(r, "desde"))
	ends, ok2 := parseAnnounceTime(formVal(r, "hasta"))
	var incident *uuid.UUID
	ok3 := true
	if v := formVal(r, "incidente"); v != "" {
		id, err := uuid.Parse(v)
		incident, ok3 = &id, err == nil
	}
	if !ok1 || !ok2 || !ok3 {
		s.fail(w, r, http.StatusBadRequest, textos.OrgBFormNoEntendido.T(r.Context()), textos.OrgBRevisaFechas.T(r.Context()))
		return
	}
	err := s.accounts.PublishAnnouncement(r.Context(), c, r.PostFormValue("texto"), starts, ends, incident)
	s.announcementDone(w, r, err, textos.OrgBAvisoPublicado.T(r.Context()))
}

func (s *Server) withdrawAnnouncement(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	s.announcementDone(w, r, s.accounts.WithdrawAnnouncement(r.Context(), c), textos.OrgBAvisoQuitado.T(r.Context()))
}
