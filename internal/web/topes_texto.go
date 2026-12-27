package web

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// textLimit son los topes de lo que se escribe (accounts/escritura.go): tiene un rol quien es de la organización o tiene uno en el
// proyecto, y el cupo de issues de quien no lo tiene baja con la reputación.
func (s *Server) textLimit() *accounts.TextLimit {
	return &accounts.TextLimit{
		LabelsPerHour: s.cfg.LabelsPerHour, LabelsPerDay: s.cfg.LabelsPerDay,
		NotesPerHour: s.cfg.NotesPerHour, NotesPerDay: s.cfg.NotesPerDay,
		HasRole: func(ctx context.Context, u store.User, project uuid.UUID) bool {
			p, err := s.q.ProjectByID(ctx, project)
			return err == nil && s.authz.Member(ctx, authz.ActorOf(u), authz.ProjectRes(p))
		},
		IssuesPerDayOf: func(ctx context.Context, u store.User) (int, error) {
			q, _, err := s.com.QuotasOf(ctx, u)
			return q.IssuesPerDay, err
		},
	}
}

// limitNotices pone los topes de avisos entre personas (conv/avisos.go). Sin topes configurados, solo vale el bloqueo.
func (s *Server) limitNotices() {
	member := s.textLimit().HasRole
	s.conv.Member = func(ctx context.Context, userID, projectID uuid.UUID) bool {
		u, err := s.q.GetUser(ctx, userID)
		return err == nil && member(authz.WithoutSession(ctx), u, projectID) // se pregunta por otra persona
	}
	if s.cfg.MentionsPerComment > 0 || s.cfg.NoticesPerDay > 0 {
		s.conv.Limits = &conv.NoticeLimits{PerComment: s.cfg.MentionsPerComment, PerDay: s.cfg.NoticesPerDay}
	}
}

// unread responde a una escritura que no se hizo porque no se pudo leer su texto (md.ErrUnavailable): nada cambió.
func (s *Server) unread(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusServiceUnavailable
	if errors.Is(err, md.ErrUnreadable) {
		status, err = http.StatusUnprocessableEntity, md.ErrUnreadable
	} else {
		w.Header().Set("Retry-After", "5")
		err = md.ErrUnavailable
	}
	if wantsJSON(r) {
		s.writeJSON(w, status, map[string]string{"error": idioma.Mensaje(r.Context(), err)})
		return
	}
	s.fail(w, r, status, textos.EnjambreAccesoNoSeGuardo.T(r.Context()), idioma.Mensaje(r.Context(), err))
}

// overLimit responde a una escritura que los topes de texto negaron o que no se pudo leer, y dice si lo hizo.
func (s *Server) overLimit(w http.ResponseWriter, r *http.Request, err error) bool {
	if conv.IsHeld(err) { // primeras.go
		s.answerHeld(w, r, err)
		return true
	}
	if errors.Is(err, md.ErrUnavailable) {
		s.unread(w, r, err)
		return true
	}
	var e *accounts.Error
	if !errors.As(err, &e) || (e.Kind != accounts.KindRate && e.Kind != accounts.KindConflict) {
		return false
	}
	status, title := accounts.HTTPStatus(err), textos.EnjambreAccesoEsperaEscribir.T(r.Context())
	tope.SetRetryAfter(w.Header(), e.Retry)
	if e.Kind == accounts.KindConflict {
		title = textos.EnjambreAccesoNoCabeTexto.T(r.Context())
		if e.Reason == accounts.ReasonOpenCap || e.Reason == accounts.ReasonOrgOpenCap {
			title = textos.EnjambreAccesoTopeAbiertos.T(r.Context())
		}
	}
	if wantsJSON(r) {
		s.writeJSON(w, status, map[string]string{"error": e.Msg})
		return true
	}
	s.fail(w, r, status, title, e.Msg)
	return true
}
