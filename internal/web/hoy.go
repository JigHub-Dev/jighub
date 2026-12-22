package web

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/hoy"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// «Hoy» (/hoy): qué hicieron tus agentes en las últimas 24 horas, qué se revirtió y qué te espera; y su correo diario, que
// está apagado hasta que la persona lo enciende (docs/diseno/RESUMEN-DEL-DIA.md). Las cifras las arma internal/hoy.

const (
	dayDigestHour  = 12  // hora UTC desde la que se prepara el correo del día
	dayDigestBatch = 500 // personas por pasada; las demás, en la siguiente
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /hoy", s.needUser(s.todayPage))
		g.HandleFunc("POST /hoy/correo", s.needUser(s.todayEmail))
	})
}

// TodayVM es el dato de la página «Hoy».
type TodayVM struct {
	Page
	S     hoy.Summary
	Email bool // el correo diario está encendido
}

// todaySummary es el resumen de u con lo que puede ver ahora. inMail: solo lo que un correo puede nombrar, lo de proyectos.
func (s *Server) todaySummary(ctx context.Context, u store.User, now time.Time, inMail bool) (hoy.Summary, error) {
	projects, _ := s.visibleProjects(ctx, &u)
	readers, me := notify.NewReader(s.q), actorOf(&u)
	return hoy.Load(ctx, s.q, u.ID, hoy.Access{
		Projects: projects,
		Member:   func(p store.Project) bool { return s.isMember(ctx, p, &u) },
		Shows: func(kind string, project *uuid.UUID) bool {
			if inMail && project == nil {
				return false
			}
			return readers.Shows(ctx, me, kind, project, nil)
		},
	}, now)
}

func (s *Server) todayPage(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	vm := TodayVM{Page: s.pageFor(w, r, u, "Hoy", "hoy", Crumb{Label: "Hoy"})}
	var err error
	if vm.S, err = s.todaySummary(ctx, u, time.Now(), false); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos armar tu resumen", err.Error())
		return
	}
	if prefs, err := s.q.GetPrefs(ctx, u.ID); err == nil {
		vm.Email = prefs.DailySummary
	}
	s.render(w, r, http.StatusOK, todayView(vm))
}

func (s *Server) todayEmail(w http.ResponseWriter, r *http.Request, u store.User) {
	on := r.PostFormValue("correo") == "si"
	err := s.q.SetDailySummary(r.Context(), store.SetDailySummaryParams{UserID: u.ID, Enabled: on})
	msg := "Ya no te llegará el resumen diario."
	if on {
		msg = "Te llegará el resumen a tu correo de avisos, los días en que haya algo."
	}
	s.finish(w, r, "/hoy", err, msg)
}

// dailyDigests prepara el correo del día de quienes lo encendieron. Corre con el mantenimiento y es idempotente: la clave del
// evento es persona y día, haya o no algo que contar.
func (s *Server) dailyDigests(ctx context.Context, now time.Time) (int, error) {
	now = now.UTC()
	if now.Hour() < dayDigestHour {
		return 0, nil
	}
	day := now.Format("2006-01-02")
	ids, err := s.q.ListDailySummaryUsers(ctx, store.ListDailySummaryUsersParams{Day: day, Tope: dayDigestBatch})
	if err != nil {
		return 0, err
	}
	hub := s.vivo.hub
	if hub == nil {
		hub = notify.New(s.q, nil, nil)
	}
	sent := 0
	for _, id := range ids {
		u, err := s.q.GetUser(ctx, id)
		if err != nil {
			continue
		}
		sum, err := s.todaySummary(ctx, u, now, true)
		if err != nil {
			slog.Warn("resumen del día: no se pudo armar", "usuario", u.Handle, "error", err)
			continue
		}
		ev := notify.Event{Kind: notify.KindDayDigest, Key: notify.DayDigestKey(id, day), Title: "sin novedades"}
		// Sin un proyecto que nombrar no habría con qué comprobar el permiso al enseñarlo: no se deja.
		tell := !sum.Empty() && len(sum.ProjectIDs) > 0
		if tell {
			lines := make([]notify.DayLine, len(sum.Agents))
			for i, a := range sum.Agents {
				lines[i] = notify.DayLine{Agent: a.Name, Changes: a.Changes, Reverted: a.Reverted, Projects: a.Projects}
			}
			ev.Title, ev.Body = notify.DayText(notify.DayCounts{Changes: sum.Changes, Reverted: len(sum.Reverts), Questions: len(sum.Questions),
				Proposals: len(sum.Proposals), Pending: sum.PendingTotal()}, lines)
			ev.Targets = []uuid.UUID{id}
			ev.Href = "/hoy"
			ev.Mail = notify.CatToday
			ev.Data = map[string]any{"proyectos": sum.ProjectIDs}
		}
		fresh, err := hub.Publish(ctx, ev)
		if err != nil {
			return sent, err
		}
		if fresh && tell {
			sent++
		}
	}
	return sent, nil
}
