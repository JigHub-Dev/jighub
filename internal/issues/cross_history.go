package issues

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Historia de las relaciones con otro proyecto que dejan de estar (tabla issue_parent_history): el padre que se sustituye (poner
// a un issue otro padre suelta el que tenía, aunque quien lo hace no lea su proyecto), el padre que se quita a mano y el bloqueo
// que se quita a mano. Se anota en el hijo (o en el bloqueado) y solo lo ve quien puede leer el otro proyecto. No va a la línea
// de tiempo, ni a eventos ni a la exportación, y no cambia la fecha del issue: para los demás no hubo nada.

const (
	// NoticeSubReplaced es el aviso a quien sigue un padre que dejó de serlo.
	NoticeSubReplaced = "sub_replaced"
	// NoticeDepRemoved es el aviso a quien sigue un bloqueador cuyo bloqueo se quitó.
	NoticeDepRemoved = "dep_removed"
)

// DroppedRelation es un padre o un bloqueador anterior de otro proyecto, tal como lo ve quien puede leerlo.
type DroppedRelation struct {
	Ref
	ID        int64
	Project   string // slug
	Block     bool   // era un bloqueador; si no, el padre
	Removed   bool   // se quitó a mano; si no, lo sustituyó otro padre
	Actor     string
	ActorKind string
	At        time.Time
}

// DroppedRelations devuelve los padres y bloqueadores anteriores de un issue que quien mira puede leer, del más antiguo al más
// nuevo.
func (s *Service) DroppedRelations(ctx context.Context, p conv.Project, number int) ([]DroppedRelation, error) {
	i, err := s.Get(ctx, p, number)
	if err != nil {
		return nil, err
	}
	return s.DroppedRelationsOf(ctx, p, i)
}

// DroppedRelationsOf es DroppedRelations para quien ya leyó el issue.
func (s *Service) DroppedRelationsOf(ctx context.Context, p conv.Project, i Issue) ([]DroppedRelation, error) {
	rows, err := s.q.ListParentHistory(ctx, store.ListParentHistoryParams{ChildID: i.ID, OrgID: p.OrgID})
	if err != nil {
		return nil, err
	}
	var out []DroppedRelation
	for _, r := range rows {
		if r.IssuesOff || !conv.CanRead(ctx, p.ID, r.ProjectID) {
			continue
		}
		out = append(out, DroppedRelation{Ref: ref(r.Number, r.Title, r.State, r.CloseReason), ID: r.ID, Project: r.ProjectSlug,
			Block: r.WasBlock, Removed: r.Removed, Actor: r.ActorName, ActorKind: r.ActorKind, At: r.ReplacedAt.Time})
	}
	return out, nil
}

// dropCrossParent suelta, dentro de la transacción de q, el padre de otro proyecto de `child` (si tenía) y lo anota. Devuelve
// los que soltó, distintos de `next`, para avisar después de confirmar (notifyParentReplaced).
func dropCrossParent(ctx context.Context, q *store.Queries, child, next uuid.UUID, actor conv.Actor) ([]uuid.UUID, error) {
	old, err := q.RemoveCrossParent(ctx, child)
	if err != nil {
		return nil, err
	}
	var out []uuid.UUID
	for _, id := range old {
		if id == next {
			continue
		}
		if err := q.AddParentHistory(ctx, store.AddParentHistoryParams{ChildID: child, ParentID: id, ActorKind: actor.Kind, ActorName: actor.Name}); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, nil
}

// notifyParentReplaced avisa a quien sigue cada padre soltado. El cambio ya está hecho: un fallo al avisar solo se registra.
func (s *Service) notifyParentReplaced(ctx context.Context, child conv.Project, number int, parents []uuid.UUID, actor conv.Actor) {
	for _, id := range parents {
		if err := s.tellDropped(ctx, child, number, id, false, actor); err != nil {
			slog.ErrorContext(ctx, "issues: no se pudo avisar del padre sustituido", "issue", number, "error", err)
		}
	}
}

// tellDropped avisa a quien sigue el otro extremo (el padre o el bloqueador) de que dejó de serlo. Solo a cuentas que todavía
// lo leen y leen el hijo: a quien no lee el hijo no se le dice nada, porque hasta que «algo» dejó de colgar de ahí le delataría
// que había uno.
func (s *Service) tellDropped(ctx context.Context, child conv.Project, number int, other uuid.UUID, block bool, actor conv.Actor) error {
	row, err := s.q.CrossIssueByID(ctx, other)
	if err != nil {
		return err
	}
	p := conv.Project{ID: row.ProjectID, OrgID: child.OrgID, OrgSlug: child.OrgSlug, Slug: row.ProjectSlug}
	ids, err := s.q.IssueNoticeRecipients(ctx, store.IssueNoticeRecipientsParams{ProjectID: p.ID, SubjectKey: strconv.Itoa(int(row.Number))})
	if err != nil {
		return err
	}
	kid := child.Slug + "#" + strconv.Itoa(number)
	kind, text := NoticeSubReplaced, row.Title+" ("+kid+" ya no es sub-issue suyo)"
	if block {
		kind, text = NoticeDepRemoved, row.Title+" (ya no bloquea a "+kid+")"
	}
	for _, u := range ids {
		if actor.UserID != nil && *actor.UserID == u || !s.userReads(ctx, u, p.ID, p.ID) || !s.userReads(ctx, u, p.ID, child.ID) {
			continue
		}
		u := u
		if err := s.conv.Notify(ctx, Subject(p, int(row.Number)), &u, "", kind, actor, text); err != nil {
			return err
		}
	}
	return nil
}
