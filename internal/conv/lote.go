package conv

// Revisión por lotes (como «Start a review» de GitHub): un comentario por línea puede quedar pendiente (`CommentInput.Pending`,
// columna `conv_comments.pending_by`). Un pendiente solo existe para su autor: `Load` y las demás lecturas lo ocultan a
// los demás, y no avisa, no deja referencias cruzadas, no suscribe ni dispara webhooks. `PublishPending` los publica todos de
// golpe, deja un solo evento «revisión enviada» y recién entonces avisa de las menciones.

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/db"
	"jighub/internal/md"
	"jighub/internal/store"
)

// pendingVisible dice si actor puede tocar el comentario: uno publicado es de todos (los permisos los decide la capa web); un
// pendiente, solo de su autor.
func pendingVisible(c store.ConvComment, actor Actor) bool {
	return c.PendingBy == nil || (actor.UserID != nil && *actor.UserID == *c.PendingBy)
}

// PendingCount es cuántos comentarios pendientes tiene una persona en un sujeto.
func (s *Service) PendingCount(ctx context.Context, sub Subject, userID uuid.UUID) (int, error) {
	if err := s.subjectOK(sub); err != nil {
		return 0, err
	}
	n, err := s.q.CountPendingComments(ctx, store.CountPendingCommentsParams{PendingBy: &userID, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	return int(n), err
}

// DiscardPending borra todos los pendientes de una persona en un sujeto (nunca se publicaron: no queda historial). Devuelve
// cuántos eran.
func (s *Service) DiscardPending(ctx context.Context, sub Subject, userID uuid.UUID) (int, error) {
	if err := s.subjectOK(sub); err != nil {
		return 0, err
	}
	var n int
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		rows, err := q.DiscardPendingComments(ctx, store.DiscardPendingCommentsParams{PendingBy: &userID, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
		if err != nil {
			return err
		}
		n = len(rows)
		for _, c := range rows {
			if err := s.releaseComment(ctx, q, c); err != nil {
				return err
			}
		}
		return nil
	})
	return n, err
}

// MaxReview es cuántos comentarios por línea caben en un veredicto mandado de una vez (AddReview).
const MaxReview = 50

// AddReview guarda como pendientes los comentarios por línea que llegan junto a un veredicto (API, MCP, `jh`): todos o ninguno.
// A diferencia de «Empezar revisión», los puede mandar un agente, porque se publican en la misma petición (PublishPending).
// Devuelve sus ids, para quitarlos si el veredicto no llega a guardarse.
func (s *Service) AddReview(ctx context.Context, sub Subject, actor Actor, in []CommentInput) ([]uuid.UUID, error) {
	if err := s.subjectOK(sub); err != nil {
		return nil, err
	}
	if !actor.valid() || actor.UserID == nil || len(in) > MaxReview {
		return nil, ErrBadPending
	}
	if err := s.Writable(ctx, sub); err != nil {
		return nil, err
	}
	if held, err := s.Holds(ctx, sub.Project, actor); err != nil {
		return nil, err
	} else if held {
		return nil, ErrHeldReview
	}
	rows := make([]store.InsertCommentParams, len(in))
	for i, c := range in {
		body, err := checkBody(c.Body)
		if err != nil {
			return nil, err
		}
		rows[i] = store.InsertCommentParams{
			ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key, Role: "comment",
			AuthorKind: actor.Kind, AuthorID: actor.UserID, AuthorName: actor.Name, Body: s.pinLines(ctx, sub, body, ""), PendingBy: actor.UserID,
		}
		if c.Anchor == nil || c.ThreadID != nil {
			return nil, ErrBadPending
		}
		if err := setAnchor(&rows[i], c.Anchor); err != nil {
			return nil, err
		}
	}
	var ids []uuid.UUID
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		ids = nil
		for _, p := range rows {
			if err := s.ChargeIn(ctx, q, actor, sub.Project.ID, WriteComment, len(p.Body)+len(p.AnchorCtx)); err != nil {
				return err
			}
			c, err := q.InsertComment(ctx, p)
			if err != nil {
				return err
			}
			ids = append(ids, c.ID)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// Batch es lo que acompaña a los comentarios al enviarlos: el tipo de revisión (`comment`, `ok` o `concern`) y su resumen.
type Batch struct {
	State string
	Body  string
	Sent  *[]store.ConvComment // si no es nil, recibe lo publicado
}

// PublishPending publica de golpe los pendientes de actor en el sujeto: en una sola transacción pasan a ser comentarios
// normales (con la hora del envío), registran sus referencias, avisan de las menciones, suscriben a quien los escribió y dejan
// un solo evento `review_submitted` con el número de comentarios. Devuelve cuántos publicó (0 si no había ninguno: entonces no
// hace nada, ni evento). Dos envíos a la vez se atienden uno tras otro: el segundo ve 0.
func (s *Service) PublishPending(ctx context.Context, sub Subject, actor Actor, b Batch) (int, error) {
	if err := s.subjectOK(sub); err != nil {
		return 0, err
	}
	if actor.UserID == nil {
		return 0, ErrBadPending
	}
	if err := s.checkLocked(ctx, sub); err != nil {
		return 0, err
	}
	pending, err := s.q.PendingBodies(ctx, store.PendingBodiesParams{PendingBy: actor.UserID, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
	if err != nil {
		return 0, err
	}
	refs, err := read(ctx, pending...)
	if err != nil {
		return 0, err
	}
	// Lo que se dejó pendiente antes de poner la retención no sale sin pasar por ella.
	if len(pending) > 0 {
		if held, err := s.Holds(ctx, sub.Project, actor); err != nil {
			return 0, err
		} else if held {
			return 0, ErrHeldReview
		}
	}
	var rows []store.ConvComment
	err = func() error {
		tx, err := s.pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		ctx, end := db.WithTx(ctx, tx)
		defer end()
		if _, err := tx.Exec(ctx, "select pg_advisory_xact_lock(hashtextextended($1, 0))", "lote:"+actor.UserID.String()+":"+sub.Project.ID.String()+":"+sub.Kind+":"+sub.Key); err != nil {
			return err
		}
		q := store.New(tx)
		rows, err = q.PublishPendingComments(ctx, store.PublishPendingCommentsParams{PendingBy: actor.UserID, ProjectID: sub.Project.ID, SubjectKind: sub.Kind, SubjectKey: sub.Key})
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		for _, c := range rows {
			if err := s.afterWrite(ctx, q, sub, c, actor, c.Body, map[string]bool{}, refs); err != nil {
				return err
			}
		}
		if err := s.autoSubscribe(ctx, q, sub, *actor.UserID, ReasonComment); err != nil {
			return err
		}
		data := map[string]any{"count": len(rows), "state": b.State}
		if b.State == "comment" && b.Body != "" { // en «revisado» y «con reparos» el resumen vive en la revisión
			data["body"] = md.Excerpt(b.Body, 280)
		}
		if err := s.event(ctx, q, sub, actor, "review_submitted", data); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}()
	if err != nil || len(rows) == 0 {
		return 0, err
	}
	for _, c := range rows {
		cid := c.ID
		s.occurred(ctx, Occurrence{Subject: sub, Actor: actor, Kind: "comment", CommentID: &cid, Body: c.Body})
	}
	s.occurred(ctx, Occurrence{Subject: sub, Actor: actor, Kind: "review_submitted", Data: map[string]any{"count": len(rows), "state": b.State}})
	if b.Sent != nil {
		*b.Sent = rows
	}
	return len(rows), nil
}
