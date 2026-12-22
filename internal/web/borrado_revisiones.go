package web

// Eliminar el texto de una revisión (conv/purga_resenas.go) desde la página del cambio.

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// PurgeButton es lo que se le ofrece para eliminar un texto de revisión a quien puede.
type PurgeButton struct {
	Second  bool          // el texto es de otra persona
	Pending *PendingPurge // ya pedida
}

func (b PurgeButton) label(own, asked string) string {
	if b.Second {
		return asked
	}
	return own
}

// reviewPurges son los textos de revisión del cambio @tx que who puede eliminar, por objetivo.
func (s *Server) reviewPurges(ctx context.Context, ref ProjectRef, tx uint64, who conv.Purger, x ChangeConv) (map[string]PurgeButton, error) {
	pending, err := s.pendingPurges(ctx, ref, who.UserID, func(t conv.Target) bool { return t.Kind == "review" || t.Kind == "summary" })
	if err != nil {
		return nil, err
	}
	out := map[string]PurgeButton{}
	add := func(target string, w conv.Writer) error {
		own, _, err := s.conv.WroteAs(ctx, ref.Project.ID, who.UserID, w)
		if err != nil || !own && !who.Moderator {
			return err
		}
		b := PurgeButton{Second: !own}
		if p, ok := pending[target]; ok && !own {
			b.Pending = &p
		}
		out[target] = b
		return nil
	}
	for _, it := range x.Review {
		if it.Raw == "" && it.Resolution == "" {
			continue
		}
		r, err := s.q.GetReview(ctx, it.ID)
		if err != nil {
			return nil, err
		}
		for field, text := range map[string]string{conv.ReviewBody: r.Body, conv.ReviewResolution: r.Resolution} {
			if text == "" {
				continue
			}
			w, err := s.conv.ReviewWriter(ctx, r, field)
			if err != nil {
				return nil, err
			}
			if err := add(conv.ReviewTarget(r.ID, field), w); err != nil {
				return nil, err
			}
		}
	}
	for _, e := range x.Conv.Entries {
		if e.Event == nil || e.Event.Kind != "review_submitted" || str(e.Event.Data["body"]) == "" {
			continue
		}
		w, err := s.conv.WriterNamed(ctx, e.Event.Actor.Name, e.Event.At)
		if err != nil {
			return nil, err
		}
		if err := add(conv.SummaryTarget(tx, e.Event.ID), w); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// reviewTextDelete elimina el resumen de una revisión o cómo se resolvió su reparo.
func (s *Server) reviewTextDelete(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	who, ok := s.purgerOrFail(w, r, ref, u)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	rv, err := s.q.GetReview(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && rv.ProjectID != ref.Project.ID {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la revisión", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	field := formVal(r, "campo")
	if field != conv.ReviewBody && field != conv.ReviewResolution {
		s.notFound(w, r)
		return
	}
	subject := "land:" + strconv.FormatInt(rv.Tx, 10)
	to := ref.Base() + "/cambio/" + strconv.FormatInt(rv.Tx, 10) + "/revision"
	if !s.confirmed(w, r, to) {
		return
	}
	// El texto de otra persona pide además confirmar quién eres.
	if who.Moderator {
		writer, err := s.conv.ReviewWriter(ctx, rv, field)
		if err != nil {
			s.purgeFail(w, r, to, err)
			return
		}
		own, _, err := s.conv.WroteAs(ctx, ref.Project.ID, who.UserID, writer)
		if err != nil {
			s.purgeFail(w, r, to, err)
			return
		}
		if !own && !s.requireConfirmed(w, r, *u) {
			return
		}
	}
	got, err := s.conv.PurgeReviewText(ctx, ref.Project.ID, id, field, who)
	if err != nil {
		s.auditPurgeRequest(r, ref, u, subject, err)
		s.purgeFail(w, r, to, err)
		return
	}
	s.auditPurge(r, ref, u, "review", id.String(), subject, got, false)
	s.avisoSet(w, "ok", purgedDone)
	http.Redirect(w, r, to, http.StatusSeeOther)
}

// batchSummaryDelete elimina el resumen de una revisión por lotes sin resultado.
func (s *Server) batchSummaryDelete(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	who, ok := s.purgerOrFail(w, r, ref, u)
	if !ok {
		return
	}
	tx, ok := parseTx(r)
	event, err := strconv.ParseInt(r.PathValue("event"), 10, 64)
	if !ok || err != nil {
		s.notFound(w, r)
		return
	}
	e, err := s.q.GetSummaryEvent(ctx, store.GetSummaryEventParams{ID: event, ProjectID: ref.Project.ID, SubjectKey: strconv.FormatUint(tx, 10)})
	if errors.Is(err, pgx.ErrNoRows) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la revisión", "Es un fallo nuestro; mira el registro del servidor.")
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	subject := "land:" + strconv.FormatUint(tx, 10)
	to := ref.Base() + "/cambio/" + strconv.FormatUint(tx, 10) + "#conversacion"
	if !s.confirmed(w, r, to) {
		return
	}
	if who.Moderator {
		writer, err := s.conv.WriterNamed(ctx, e.ActorName, e.CreatedAt.Time)
		if err != nil {
			s.purgeFail(w, r, to, err)
			return
		}
		own, _, err := s.conv.WroteAs(ctx, ref.Project.ID, who.UserID, writer)
		if err != nil {
			s.purgeFail(w, r, to, err)
			return
		}
		if !own && !s.requireConfirmed(w, r, *u) {
			return
		}
	}
	got, err := s.conv.PurgeBatchSummary(ctx, ref.Project.ID, tx, event, who)
	if err != nil {
		s.auditPurgeRequest(r, ref, u, subject, err)
		s.purgeFail(w, r, to, err)
		return
	}
	s.auditPurge(r, ref, u, "event", strconv.FormatInt(event, 10), subject, got, false)
	s.avisoSet(w, "ok", purgedDone)
	http.Redirect(w, r, to, http.StatusSeeOther)
}
