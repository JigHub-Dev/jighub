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
	"jighub/internal/db"
	"jighub/internal/review"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// purgasDeRevision junta los textos de revisión del cambio @tx que who puede eliminar. Cada parte se lee en cuanto se sabe de
// qué textos se trata, junto con el resto de la página; en un nil, ninguna hace nada.
type purgasDeRevision struct {
	s       *Server
	ref     vbase.ProjectRef
	tx      uint64
	who     conv.Purger
	pending map[string]vbase.PendingPurge
	own     map[string]bool // por objetivo: el texto es suyo
	err     error           // el primero que falle: sin todo no se ofrece eliminar nada
}

func (p *purgasDeRevision) fail(err error) {
	if p.err == nil {
		p.err = err
	}
}

func (p *purgasDeRevision) pendientes(ctx context.Context) error {
	pending, err := p.s.pendingPurges(ctx, p.ref, p.who.UserID, func(t conv.Target) bool { return t.Kind == "review" || t.Kind == "summary" })
	p.pending = pending
	p.fail(err)
	return nil
}

func (p *purgasDeRevision) add(ctx context.Context, target string, w conv.Writer) error {
	own, _, err := p.s.conv.WroteAs(ctx, p.ref.Project.ID, p.who.UserID, w)
	if err != nil || !own && !p.who.Moderator {
		return err
	}
	p.own[target] = own
	return nil
}

// revisiones mira los textos de las revisiones, cada una a la vez que las demás.
func (p *purgasDeRevision) revisiones(ctx context.Context, items []review.Item) {
	if p == nil {
		return
	}
	var reads []func(context.Context) error
	for _, it := range items {
		if it.Raw == "" && it.Resolution == "" {
			continue
		}
		reads = append(reads, func(ctx context.Context) error {
			r, err := p.s.q.GetReview(ctx, it.ID)
			if err != nil {
				return err
			}
			for _, field := range []string{conv.ReviewBody, conv.ReviewResolution} {
				if field == conv.ReviewBody && r.Body == "" || field == conv.ReviewResolution && r.Resolution == "" {
					continue
				}
				w, err := p.s.conv.ReviewWriter(ctx, r, field)
				if err != nil {
					return err
				}
				if err := p.add(ctx, conv.ReviewTarget(r.ID, field), w); err != nil {
					return err
				}
			}
			return nil
		})
	}
	p.fail(db.Juntas(ctx, reads...))
}

// resumenes mira los resúmenes que la conversación guarda como eventos.
func (p *purgasDeRevision) resumenes(ctx context.Context, entries []conv.Entry) {
	if p == nil {
		return
	}
	var reads []func(context.Context) error
	for _, e := range entries {
		if e.Event == nil || e.Event.Kind != "review_submitted" || vbase.Str(e.Event.Data["body"]) == "" {
			continue
		}
		reads = append(reads, func(ctx context.Context) error {
			w, err := p.s.conv.WriterNamed(ctx, e.Event.Actor.Name, e.Event.At)
			if err != nil {
				return err
			}
			return p.add(ctx, conv.SummaryTarget(p.tx, e.Event.ID), w)
		})
	}
	p.fail(db.Juntas(ctx, reads...))
}

// botones son los textos que se pueden eliminar, por objetivo.
func (p *purgasDeRevision) botones() (map[string]vbase.PurgeButton, error) {
	if p.err != nil {
		return nil, p.err
	}
	out := map[string]vbase.PurgeButton{}
	for target, own := range p.own {
		b := vbase.PurgeButton{Second: !own}
		if pending, ok := p.pending[target]; ok && !own {
			b.Pending = &pending
		}
		out[target] = b
	}
	return out, nil
}

// reviewTextDelete elimina el resumen de una revisión o cómo se resolvió su reparo.
func (s *Server) reviewTextDelete(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionAgentesRevisionNoLeimos.T(ctx), textos.RevisionAgentesRevisionMiraRegistro.T(ctx))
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
func (s *Server) batchSummaryDelete(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionAgentesRevisionNoLeimos.T(ctx), textos.RevisionAgentesRevisionMiraRegistro.T(ctx))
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
