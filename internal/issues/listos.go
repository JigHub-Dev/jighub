package issues

import (
	"context"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Cuando se cierra el último sub-issue abierto de un padre, el padre se entera: un evento en su historia y un aviso en la
// bandeja a quien lo tiene asignado y a quien lo abrió (en un plan, quien lo repartió). El padre no se cierra solo.

// NoticeSubsDone es el tipo de ese aviso y de su evento.
const NoticeSubsDone = "subs_done"

// notifyParentReady va después de cerrar `closed`, que ya está guardado: un fallo aquí se apunta y no deshace nada.
func (s *Service) notifyParentReady(ctx context.Context, p conv.Project, closed Issue, actor conv.Actor) {
	if err := s.parentReady(ctx, p, closed, actor); err != nil {
		slog.ErrorContext(ctx, "issues: no se pudo avisar al padre de que sus sub-issues están cerrados", "issue", closed.Number, "error", err)
	}
}

func (s *Service) parentReady(ctx context.Context, p conv.Project, closed Issue, actor conv.Actor) error {
	ref, err := s.q.IssueParentRef(ctx, closed.ID)
	if isNoRows(err) {
		return s.crossParentReady(ctx, p, closed, actor)
	} else if err != nil || ref.State != "open" {
		return err
	}
	counts, err := s.q.IssueRelationCounts(ctx, ref.ID)
	if err != nil || counts.SubClosed < counts.SubTotal {
		return err
	}
	number := int(ref.Number)
	sub := Subject(p, number)
	// El evento habla solo de los sub-issues del proyecto, que es lo que ve cualquiera que lee la historia del padre.
	if err := s.conv.RecordEvent(ctx, sub, actor, NoticeSubsDone, map[string]any{"by": closed.Number}); err != nil {
		return err
	}
	if s.OnPlanDone != nil {
		s.OnPlanDone(ctx, p, actor, number, int(counts.SubTotal))
	}
	as, err := s.q.ListAssignees(ctx, ref.ID)
	if err != nil {
		return err
	}
	if as, err = s.withAuthor(ctx, p, number, as); err != nil {
		return err
	}
	away, err := s.q.CrossChildCounts(ctx, ref.ID)
	if err != nil {
		return err
	}
	text := ref.Title + " (cerrado el último sub-issue, #" + strconv.Itoa(closed.Number) + ")"
	for _, a := range as {
		// Quien lee un proyecto de fuera con un sub-issue abierto aún no los tiene todos cerrados.
		if a.UserID != nil && slices.ContainsFunc(away, func(k store.CrossChildCountsRow) bool {
			return k.Closed < k.Total && s.userReads(ctx, *a.UserID, p.ID, k.ProjectID)
		}) {
			continue
		}
		if err := s.tellSubsDone(ctx, sub, a.Kind, a.Name, a.UserID, actor, text); err != nil {
			return err
		}
	}
	return nil
}

// crossParentReady es lo mismo cuando el padre es de otro proyecto. Solo se entera quien puede leer el del hijo: a los demás un
// aviso les diría que existe. El texto no nombra al hijo (lo puede leer un token que no llegue a él) y no queda evento en la
// historia del padre, que la leen otros.
func (s *Service) crossParentReady(ctx context.Context, p conv.Project, closed Issue, actor conv.Actor) error {
	rows, err := s.q.ListCrossLinks(ctx, store.ListCrossLinksParams{IssueID: closed.ID, OrgID: p.OrgID})
	if err != nil {
		return err
	}
	for _, r := range rows {
		if r.Kind != crossParent || r.Outgoing || r.State != "open" || r.IssuesOff {
			continue
		}
		counts, err := s.q.IssueRelationCounts(ctx, r.OtherID)
		if err != nil || counts.SubClosed < counts.SubTotal {
			return err
		}
		away, err := s.q.CrossChildCounts(ctx, r.OtherID)
		if err != nil {
			return err
		}
		as, err := s.q.ListAssignees(ctx, r.OtherID)
		if err != nil {
			return err
		}
		parent := conv.Project{ID: r.ProjectID, OrgID: p.OrgID, OrgSlug: p.OrgSlug, Slug: r.ProjectSlug}
		if as, err = s.withAuthor(ctx, parent, int(r.Number), as); err != nil {
			return err
		}
		sub := Subject(parent, int(r.Number))
		text := r.Title + " (cerrados todos sus sub-issues)"
		for _, a := range as {
			if a.UserID == nil || !s.userReads(ctx, *a.UserID, r.ProjectID, p.ID) || slices.ContainsFunc(away, func(k store.CrossChildCountsRow) bool {
				return k.Closed < k.Total && s.userReads(ctx, *a.UserID, r.ProjectID, k.ProjectID)
			}) {
				continue
			}
			if err := s.tellSubsDone(ctx, sub, a.Kind, a.Name, a.UserID, actor, text); err != nil {
				return err
			}
		}
	}
	return nil
}

// withAuthor suma a quienes tienen el issue asignado quien lo abrió, si no está ya.
func (s *Service) withAuthor(ctx context.Context, p conv.Project, number int, as []store.IssueAssignee) ([]store.IssueAssignee, error) {
	i, err := s.Get(ctx, p, number)
	if err != nil {
		return nil, err
	}
	kind := i.Author.Kind
	if kind == "user" { // un autor es "user"; un asignado, "person"
		kind = "person"
	}
	if slices.ContainsFunc(as, func(a store.IssueAssignee) bool {
		return a.Kind == kind && strings.EqualFold(a.Name, i.Author.Name) ||
			a.UserID != nil && i.AuthorID != nil && *a.UserID == *i.AuthorID
	}) {
		return as, nil
	}
	return append(as, store.IssueAssignee{IssueID: i.ID, Kind: kind, Name: i.Author.Name, UserID: i.AuthorID}), nil
}

// tellSubsDone deja el aviso a quien espera al padre, salvo a quien cerró y a quien silenció el issue.
func (s *Service) tellSubsDone(ctx context.Context, sub conv.Subject, kind, name string, user *uuid.UUID, actor conv.Actor, text string) error {
	switch {
	case kind == "person" && user != nil:
		if actor.UserID != nil && *actor.UserID == *user {
			return nil
		}
		if muted, err := s.conv.Muted(ctx, sub, *user); err != nil || muted {
			return err
		}
		return s.conv.Notify(ctx, sub, user, "", NoticeSubsDone, actor, text)
	case kind == "agent":
		if actor.Kind == "agent" && actor.Name == name {
			return nil
		}
		return s.conv.Notify(ctx, sub, nil, name, NoticeSubsDone, actor, text)
	}
	return nil
}
