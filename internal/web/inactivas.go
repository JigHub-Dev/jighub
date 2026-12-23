package web

// Los plazos del cierre de discusiones sin actividad (community/inactivas.go), en Ajustes → Discusiones.

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

func (s *Server) discussionInactivitySave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	if !s.canModerate(r.Context(), u, ref) {
		s.fail(w, r, http.StatusForbidden, "El cierre por falta de actividad es de quien mantiene el proyecto", "Lo cambia una persona.")
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	back := ref.Base() + "/ajustes/discusiones"
	var st community.Inactivity
	for _, f := range []struct {
		name string
		to   *int
	}{{"dias", &st.Days}, {"cierre", &st.CloseDays}} {
		v := strings.TrimSpace(r.PostFormValue(f.name))
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			s.finish(w, r, back, errString("Los días van en números."), "")
			return
		}
		*f.to = n
	}
	saved, err := s.com.SaveInactivity(r.Context(), ref.Project.ID, st)
	if err != nil {
		s.finish(w, r, back, comErr(err), "")
		return
	}
	s.audit.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &ref.Org.ID, Action: "project.discussion.inactivity", ResourceKind: "project", ResourceID: ref.Project.ID.String(),
		IP: clientIP(r), Detail: map[string]any{"dias": saved.Days, "cierre": saved.CloseDays}}.By(authz.ActorOf(*u)))
	msg := "Guardado: las discusiones sin actividad se avisan y se cierran."
	if saved.Days == 0 {
		msg = "Apagado: las discusiones sin actividad no se cierran solas."
	}
	s.finish(w, r, back, nil, msg)
}
