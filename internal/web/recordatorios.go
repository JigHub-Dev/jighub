package web

// «Recordármelo» en la página de una conversación (internal/recordatorios).

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/recordatorios"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	for k, v := range map[string][2]string{
		"recordatorio":         {"ok", "Te lo recordaremos en «Avisos»."},              // idioma: no (pendiente: flashTexts, ver textos.EnjambreParteFlash*)
		"recordatorio-quitado": {"ok", "Recordatorio quitado."},                        // idioma: no (pendiente: flashTexts, ver textos.EnjambreParteFlash*)
		"recordatorio-no":      {"aviso", "Elige una fecha futura, de aquí a un año."}, // idioma: no (pendiente: flashTexts, ver textos.EnjambreParteFlash*)
	} {
		flashTexts[k] = v
	}
}

func (s *Server) registerReminders(p *http.ServeMux) {
	p.HandleFunc("POST /{org}/{proj}/issues/{n}/recordatorio", s.project(s.writer(authz.ProjectRead, s.reminderAction("issue"))))
	p.HandleFunc("POST /{org}/{proj}/propuestas/{n}/recordatorio", s.project(s.writer(authz.ProjectRead, s.reminderAction("proposal"))))
	p.HandleFunc("POST /{org}/{proj}/discusiones/{n}/recordatorio", s.project(s.writer(authz.ProjectRead, s.reminderAction("discussion"))))
}

func reminderFor(u store.User) uuid.UUID {
	if u.ResponsibleUserID != nil {
		return *u.ResponsibleUserID
	}
	return u.ID
}

func reminderTarget(ref vbase.ProjectRef, sub conv.Subject) recordatorios.Target {
	return recordatorios.Target{Org: ref.Org.Slug, Project: ref.Project.Slug, Sub: sub}
}

// reminderVM es nil para quien no ha entrado.
func (s *Server) reminderVM(ctx context.Context, ref vbase.ProjectRef, u *store.User, sub conv.Subject, base string) *vbase.ReminderVM {
	if u == nil {
		return nil
	}
	at, err := recordatorios.New(s.q).Get(ctx, reminderFor(*u), reminderTarget(ref, sub))
	if err != nil {
		slog.WarnContext(ctx, "no se pudo leer el recordatorio", "error", err)
		return nil
	}
	return &vbase.ReminderVM{Base: base, At: at}
}

func (s *Server) reminderAction(kind string) writeFn {
	return func(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
		ctx := r.Context()
		sub, base, ok := s.summaryPage(w, r, ref, u, kind)
		if !ok {
			return
		}
		if r.FormValue("volver") == "" {
			r.Form.Set("volver", base)
		}
		svc, t := recordatorios.New(s.q), reminderTarget(ref, sub)
		code := "recordatorio"
		var err error
		if r.FormValue("accion") == "quitar" {
			code = "recordatorio-quitado"
			if err = svc.Cancel(ctx, reminderFor(u), t); errors.Is(err, recordatorios.ErrNotFound) {
				err = nil
			}
		} else {
			// El botón trae la opción; el campo de fecha, un día concreto.
			when := r.FormValue("cuando")
			if when == "" {
				when = r.FormValue("dia")
			}
			var at time.Time
			if at, err = recordatorios.When(when, time.Now()); err == nil {
				err = svc.Set(ctx, reminderFor(u), t, at)
			}
		}
		if err != nil {
			if !errors.Is(err, recordatorios.ErrWhen) {
				s.logErr(r, err)
			}
			code = "recordatorio-no"
		}
		s.done(w, r, ref, code, "")
	}
}
