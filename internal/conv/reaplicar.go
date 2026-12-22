package conv

// Volver a eliminar lo que ya estaba eliminado cuando se restaura un respaldo anterior (internal/purgados). Aquí no se pide
// la segunda persona ni se mira lo que guarda la moderación: todo eso se miró al eliminarlo. Solo lo llama el arranque, con la
// lista (web.ReapplyPurged). Lo que en esta base no existe, también lo de otra instalación, se pasa por alto.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/purgados"
	"jighub/internal/store"
)

// reappliedBy es quién consta que eliminó lo que se vuelve a eliminar: la lista no guarda personas.
const reappliedBy = "restauración"

// ReapplyPurge vuelve a eliminar lo que dice la línea e sobre la conversación o una revisión. Repetirlo no hace nada.
func (s *Service) ReapplyPurge(ctx context.Context, e purgados.Entry) error {
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		switch e.Kind {
		case purgados.Comment, purgados.Version:
			_, c, err := lockChain(ctx, q, e.ID)
			if errors.Is(err, pgx.ErrNoRows) || err == nil && c.ProjectID != e.Project {
				return nil
			}
			if err != nil {
				return err
			}
			if e.Kind == purgados.Comment {
				return s.reapplyComment(ctx, q, c)
			}
			return s.reapplyVersion(ctx, q, c, e)
		case purgados.Review:
			return s.reapplyReview(ctx, q, e.Project, e.ID, e.Field)
		case purgados.Summary:
			return reapplySummary(ctx, q, e.Project, e.Number, e.From)
		}
		return fmt.Errorf("conv: no se sabe volver a eliminar «%s»", e.Kind)
	})
}

// reapplyComment deja la fila de c eliminada, también si en esta base todavía no estaba borrada.
func (s *Service) reapplyComment(ctx context.Context, q *store.Queries, c store.ConvComment) error {
	if c.PurgedAt.Valid {
		return nil
	}
	if !c.DeletedAt.Valid {
		var held *int32 // lo que cuenta en la cuota: purgeRow lo devuelve
		if c.AuthorID != nil {
			n, err := heldBytes(ctx, q, c)
			if err != nil {
				return err
			}
			h := int32(n)
			held = &h
		}
		if err := q.ReapplyDeleteComment(ctx, store.ReapplyDeleteCommentParams{ID: c.ID, DeletedBy: reappliedBy, HeldBytes: held}); err != nil {
			return err
		}
		c.DeletedAt, c.HeldBytes = pgtype.Timestamptz{Time: time.Now(), Valid: true}, held
	}
	if c.SubjectKind == WikiKind { // solo se elimina el texto de una página ya borrada
		if err := q.ReapplyDeleteWikiPage(ctx, c.ID); err != nil {
			return err
		}
	}
	if _, _, err := s.purgeRow(ctx, q, c); err != nil {
		return err
	}
	return q.CloseCommentPurgeRequests(ctx, c.ID)
}

// reapplyVersion elimina el texto que c tuvo entre e.From y e.To: la versión que se guardó en e.To y, si el respaldo es de antes
// de cambiarlo, el texto vigente. Si era la copia de una discusión (e.Copy), lo añadido detrás se queda.
func (s *Service) reapplyVersion(ctx context.Context, q *store.Queries, c store.ConvComment, e purgados.Entry) error {
	if c.PurgedAt.Valid {
		return nil
	}
	versions, err := q.ListRevisions(ctx, c.ID)
	if err != nil {
		return err
	}
	changed := false
	// added es lo que se queda de text; vacío si se elimina entero, también cuando text no llega a lo que dice la línea.
	added := func(text string) string {
		if n := int(e.Copy); n > 0 && n < len(text) && utf8.RuneStart(text[n]) {
			return text[n:]
		}
		return ""
	}
	erase := func(r store.ConvRevision) error {
		if e.Copy > 0 && strings.HasPrefix(r.Body, purgedCopy) {
			return nil // esta base ya no tiene la copia
		}
		if rest := added(r.Body); rest != "" {
			if err := q.ReplaceCopiedRevision(ctx, store.ReplaceCopiedRevisionParams{ID: r.ID, CommentID: c.ID, Body: purgedCopy + rest}); err != nil {
				return err
			}
			changed = true
			if r.Action == "delete" { // la copia que guarda un borrado no sumó nada
				return nil
			}
			return s.releaseVersion(ctx, q, c, store.ConvRevision{Action: "edit", Body: r.Body[:max(0, int(e.Copy)-len(purgedCopy))]})
		}
		n, err := q.PurgeRevision(ctx, store.PurgeRevisionParams{ID: r.ID, CommentID: c.ID, PurgedBy: reappliedBy})
		if err != nil || n != 1 {
			return err
		}
		changed = true
		if err := s.releaseVersion(ctx, q, c, r); err != nil {
			return err
		}
		return q.CloseTargetPurgeRequests(ctx, store.CloseTargetPurgeRequestsParams{ProjectID: c.ProjectID, Target: VersionTarget(c.ID, r.ID)})
	}
	for _, r := range versions {
		if !r.At.Time.Equal(e.To) || r.PurgedAt.Valid {
			continue
		}
		if err := erase(r); err != nil {
			return err
		}
		if c.DeletedAt.Valid && r.Action == "delete" && added(r.Body) == "" {
			if err := q.EmptyDeletedBody(ctx, c.ID); err != nil {
				return err
			}
			c.Body = ""
		}
	}
	// Una línea de la copia (e.Copy) no toca un texto que ya no la tiene; las demás también alcanzan lo que se escribió detrás de
	// la marca.
	gone := c.Body == "" || c.Body == purgedCopy || e.Copy > 0 && strings.HasPrefix(c.Body, purgedCopy)
	if at := setAt(c, versions); !gone && !at.Before(e.From) && at.Before(e.To) {
		// La copia que guardó un borrado es el mismo texto.
		for _, r := range versions {
			if r.Action == "delete" && r.Body == c.Body && !r.PurgedAt.Valid {
				if err := erase(r); err != nil {
					return err
				}
			}
		}
		if c.DeletedAt.Valid && e.Copy == 0 {
			if err := q.EmptyDeletedBody(ctx, c.ID); err != nil {
				return err
			}
		} else {
			body := purgedCopy + added(c.Body)
			if err := q.ReplaceCopiedBody(ctx, store.ReplaceCopiedBodyParams{ID: c.ID, Body: body}); err != nil {
				return err
			}
			if n := len(c.Body) - len(body); n > 0 && !c.DeletedAt.Valid && c.AuthorID != nil {
				if err := s.ReleaseIn(ctx, q, c.ProjectID, *c.AuthorID, n); err != nil {
					return err
				}
			}
		}
		if c.SubjectKind == WikiKind {
			if err := q.ReapplyWikiNote(ctx, store.ReapplyWikiNoteParams{CommentID: c.ID, Rev: c.Rev}); err != nil {
				return err
			}
		}
		changed = true
	}
	if !changed {
		return nil
	}
	return scrubCopies(ctx, q, c.ProjectID, c.ID)
}

func (s *Service) reapplyReview(ctx context.Context, q *store.Queries, project, review uuid.UUID, field string) error {
	r, err := q.LockReview(ctx, store.LockReviewParams{ID: review, ProjectID: project})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	text, purged := r.Body, r.BodyPurgedAt.Valid
	if field == ReviewResolution {
		text, purged = r.Resolution, r.ResolutionPurgedAt.Valid
	} else if field != ReviewBody {
		return fmt.Errorf("conv: una revisión no tiene el texto «%s»", field)
	}
	if purged || text == "" {
		return nil
	}
	writer, err := s.ReviewWriter(ctx, r, field)
	if err != nil {
		return err
	}
	t := freeText{target: ReviewTarget(review, field), tx: uint64(r.Tx), writer: writer, review: review, field: field}
	return s.eraseReviewText(ctx, q, project, t, len(text), Purger{Name: reappliedBy})
}

// reapplySummary quita el resumen de la revisión por lotes anotada en el @tx en el momento at.
func reapplySummary(ctx context.Context, q *store.Queries, project uuid.UUID, tx int64, at time.Time) error {
	events, err := q.ListEvents(ctx, store.ListEventsParams{ProjectID: project, SubjectKind: "land", SubjectKey: strconv.FormatInt(tx, 10)})
	if err != nil {
		return err
	}
	for _, e := range events {
		if e.Kind != "review_submitted" || !e.CreatedAt.Time.Equal(at) {
			continue
		}
		data := map[string]any{}
		if err := json.Unmarshal(e.Data, &data); err != nil {
			return err
		}
		if body, _ := data["body"].(string); body == "" {
			continue
		}
		if err := eraseBatchSummary(ctx, q, e.ID, data, Purger{Name: reappliedBy}); err != nil {
			return err
		}
	}
	return nil
}
