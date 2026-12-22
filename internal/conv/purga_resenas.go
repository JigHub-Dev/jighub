package conv

// Eliminar el texto de una revisión de un @N (DECISIONES D28 y D111): el resumen de quien revisó, lo que se escribió al resolver
// el reparo y el resumen de una revisión por lotes sin resultado. Las reglas son las de un título: quien lo escribió lo elimina
// solo y lo de otra persona pide una segunda. Una revisión no se puede reportar: la petición se ancla en la descripción del
// cambio, que es donde quien escribió el texto reporta y desde donde ese reporte la retiene. Se quita de la fila, de la línea de
// tiempo y de los avisos; quedan el resultado, las fechas y quién lo eliminó. Lo ya enviado por correo no se recoge.

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/purgados"
	"jighub/internal/store"
)

// Los dos textos de una revisión.
const (
	ReviewBody       = "body"
	ReviewResolution = "resolution"
)

const (
	targetReview  = "review"
	targetSummary = "summary"
)

// ReviewTarget es el objetivo de eliminar el texto field de una revisión.
func ReviewTarget(review uuid.UUID, field string) string {
	return targetReview + ":" + review.String() + ":" + field
}

// SummaryTarget es el objetivo de eliminar el resumen de la revisión por lotes anotada como event en el cambio @tx.
func SummaryTarget(tx uint64, event int64) string {
	return targetSummary + ":" + strconv.FormatUint(tx, 10) + ":" + strconv.FormatInt(event, 10)
}

// Writer es quien escribió un texto que no es un comentario. UserID nil: no consta su cuenta y nadie cuenta como autor.
type Writer struct {
	UserID *uuid.UUID
	Name   string
}

// writerNamed es quien tenía el nombre name en el momento at, para los textos que solo guardan un nombre.
func writerNamed(ctx context.Context, q store.Querier, name string, at pgtype.Timestamptz) (Writer, error) {
	w := Writer{Name: name}
	id, err := q.HandleHolderAt(ctx, store.HandleHolderAtParams{Handle: name, Moment: at})
	if errors.Is(err, pgx.ErrNoRows) {
		return w, nil
	}
	if err != nil {
		return w, err
	}
	w.UserID = &id
	return w, nil
}

// ReviewWriter es quien escribió el texto field de r: el resumen, quien revisó; la resolución, quien la firmó.
func (s *Service) ReviewWriter(ctx context.Context, r store.LandReview, field string) (Writer, error) {
	if field == ReviewBody {
		return Writer{UserID: r.ReviewerID, Name: r.ReviewerName}, nil
	}
	return writerNamed(ctx, s.q, deref(r.ResolvedBy), r.ResolvedAt)
}

// WriterNamed es quien escribió un texto que solo guarda su nombre, en el momento at.
func (s *Service) WriterNamed(ctx context.Context, name string, at time.Time) (Writer, error) {
	return writerNamed(ctx, s.q, name, pgtype.Timestamptz{Time: at, Valid: true})
}

// WroteAs es writerOf para un Writer: su cuenta o, si es la de un agente, quien responde por él.
func (s *Service) WroteAs(ctx context.Context, project, userID uuid.UUID, w Writer) (wrote bool, agentName string, err error) {
	agent, err := s.AgentOf(ctx, w.UserID)
	if err != nil {
		return false, "", err
	}
	if agent != nil {
		agentName = agent.Handle
	}
	wrote, err = s.Wrote(ctx, project, userID, w.UserID, agent)
	return wrote, agentName, err
}

// Writes dice si userID cuenta como quien escribió el texto de ask.
func (s *Service) Writes(ctx context.Context, ask PurgeAsk, userID uuid.UUID) (bool, error) {
	if ask.Writer == nil {
		return s.IsWriter(ctx, ask.Text, userID)
	}
	wrote, _, err := s.WroteAs(ctx, ask.Text.ProjectID, userID, *ask.Writer)
	return wrote, err
}

// RequestText es el texto de la petición row: el comentario donde se reporta y, si es de una revisión, quién lo escribió.
func (s *Service) RequestText(ctx context.Context, row store.PurgeRequest) (PurgeAsk, error) {
	ask := PurgeAsk{Target: row.Target}
	c, err := s.Comment(ctx, row.CommentID)
	if err != nil {
		return ask, err
	}
	ask.Text = c
	t, ok := ParseTarget(row.Target)
	if !ok {
		return ask, nil
	}
	var w Writer
	switch t.Kind {
	case targetReview:
		r, err := s.q.GetReview(ctx, t.Review)
		if err != nil {
			return ask, err
		}
		if w, err = s.ReviewWriter(ctx, r, t.Field); err != nil {
			return ask, err
		}
	case targetSummary:
		e, err := s.q.GetSummaryEvent(ctx, store.GetSummaryEventParams{ID: t.Event, ProjectID: row.ProjectID, SubjectKey: strconv.Itoa(t.Number)})
		if err != nil {
			return ask, err
		}
		if w, err = writerNamed(ctx, s.q, e.ActorName, e.CreatedAt); err != nil {
			return ask, err
		}
	default:
		return ask, nil
	}
	ask.Writer = &w
	return ask, nil
}

// AskedOfReview dice si hay una eliminación pedida, anclada en c, de un texto de revisión que escribió userID: con eso reporta
// c como quien escribió (el reporte retiene la eliminación).
func (s *Service) AskedOfReview(ctx context.Context, c store.ConvComment, userID uuid.UUID) (bool, error) {
	if c.Role != "description" || c.SubjectKind != "land" {
		return false, nil
	}
	rows, err := s.PurgeRequests(ctx, c.ProjectID)
	if err != nil {
		return false, err
	}
	for _, row := range rows {
		if row.CommentID != c.ID || row.DoneAt.Valid || row.CancelledAt.Valid {
			continue
		}
		ask, err := s.RequestText(ctx, row)
		if err != nil {
			return false, err
		}
		if ask.Writer == nil {
			continue
		}
		if wrote, err := s.Writes(ctx, ask, userID); err != nil || wrote {
			return wrote, err
		}
	}
	return false, nil
}

// changeDescription es la descripción del cambio @tx, donde se anclan las peticiones de sus revisiones (se crea vacía si falta).
func (s *Service) changeDescription(ctx context.Context, project uuid.UUID, tx uint64) (store.ConvComment, error) {
	p, err := s.q.ProjectByID(ctx, project)
	if err != nil {
		return store.ConvComment{}, err
	}
	id, err := s.EnsureDescriptionID(ctx, Subject{Project: Project{ID: p.ID, OrgID: p.OrgID, Slug: p.Slug}, Kind: "land", Key: strconv.FormatUint(tx, 10)})
	if err != nil {
		return store.ConvComment{}, err
	}
	return s.Comment(ctx, id)
}

// freeText es un texto de revisión que se va a eliminar.
type freeText struct {
	target string
	tx     uint64
	writer Writer
	review uuid.UUID // con field
	field  string    // ReviewBody o ReviewResolution; vacío: un resumen por lotes
	event  int64     // el del resumen por lotes
}

// PurgeReviewText elimina el texto field de una revisión. Si es de otra persona hace falta una segunda (conv.MayPurge): sin
// ella anota la petición y devuelve *PurgePending.
func (s *Service) PurgeReviewText(ctx context.Context, project, review uuid.UUID, field string, who Purger) (PurgedVersion, error) {
	var none PurgedVersion
	if field != ReviewBody && field != ReviewResolution {
		return none, ErrNotFound
	}
	r, err := s.q.GetReview(ctx, review)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && r.ProjectID != project {
		return none, ErrNotFound
	}
	if err != nil {
		return none, err
	}
	w, err := s.ReviewWriter(ctx, r, field)
	if err != nil {
		return none, err
	}
	return s.purgeFreeText(ctx, project, freeText{target: ReviewTarget(review, field), tx: uint64(r.Tx), writer: w, review: review, field: field}, who)
}

// PurgeBatchSummary elimina el resumen de una revisión por lotes sin resultado (la entrada event del cambio @tx), con las
// mismas reglas que PurgeReviewText.
func (s *Service) PurgeBatchSummary(ctx context.Context, project uuid.UUID, tx uint64, event int64, who Purger) (PurgedVersion, error) {
	var none PurgedVersion
	e, err := s.q.GetSummaryEvent(ctx, store.GetSummaryEventParams{ID: event, ProjectID: project, SubjectKey: strconv.FormatUint(tx, 10)})
	if errors.Is(err, pgx.ErrNoRows) {
		return none, ErrNotFound
	}
	if err != nil {
		return none, err
	}
	w, err := writerNamed(ctx, s.q, e.ActorName, e.CreatedAt)
	if err != nil {
		return none, err
	}
	return s.purgeFreeText(ctx, project, freeText{target: SummaryTarget(tx, event), tx: tx, writer: w, event: event}, who)
}

func (s *Service) purgeFreeText(ctx context.Context, project uuid.UUID, t freeText, who Purger) (PurgedVersion, error) {
	var out PurgedVersion
	wrote, agent, err := s.WroteAs(ctx, project, who.UserID, t.writer)
	if err != nil {
		return out, err
	}
	if who.UserID == uuid.Nil || MayPurge(PurgeFacts{Moderator: who.Moderator, Own: wrote}) == PurgeNever {
		return out, ErrNotAllowed
	}
	// Una revisión no se reporta: lo que la retiene es un reporte abierto en la descripción del cambio, donde se ancla la
	// petición. Quién puede confirmar se mira fuera de la transacción.
	ask := PurgeAsk{Target: t.target}
	if ask.Text, err = s.changeDescription(ctx, project, t.tx); err != nil {
		return out, err
	}
	if !wrote {
		ask.Writer = &t.writer
		if ask.Approvers, err = s.ApproversFor(ctx, ask, who.UserID); err != nil {
			return out, err
		}
	}
	var pending *PurgePending
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		pending = nil
		// Lo que se va a eliminar, bloqueado: sin texto no hay nada que pedir.
		var text string
		var event store.ConvEvent
		var data map[string]any
		if t.field != "" {
			r, err := q.LockReview(ctx, store.LockReviewParams{ID: t.review, ProjectID: project})
			if err != nil {
				return err
			}
			text = r.Body
			purged := r.BodyPurgedAt.Valid
			if t.field == ReviewResolution {
				text, purged = r.Resolution, r.ResolutionPurgedAt.Valid
			}
			if purged {
				return ErrPurged
			}
		} else {
			var err error
			event, err = q.LockSummaryEvent(ctx, store.LockSummaryEventParams{ID: t.event, ProjectID: project, SubjectKey: strconv.FormatUint(t.tx, 10)})
			if err != nil {
				return err
			}
			if err := json.Unmarshal(event.Data, &data); err != nil {
				return err
			}
			if done, _ := data["body_purged"].(bool); done {
				return ErrPurged
			}
			text, _ = data["body"].(string)
		}
		if text == "" {
			return ErrNotFound
		}
		var askedBy string
		_, anchor, err := lockChain(ctx, q, ask.Text.ID)
		if err != nil {
			return err
		}
		reported, err := hasOpenReport(ctx, q, anchor)
		if err != nil {
			return err
		}
		if wrote {
			if reported {
				return ErrKept // a quien lo escribió no se le dice por qué
			}
			if err := q.CloseTargetPurgeRequests(ctx, store.CloseTargetPurgeRequestsParams{ProjectID: project, Target: t.target}); err != nil {
				return err
			}
		} else {
			if reported {
				return ErrReported
			}
			ask.Text = anchor
			askedBy, pending, err = s.SecondPerson(ctx, q, ask, who, PurgeFacts{Moderator: who.Moderator})
			if err != nil || pending != nil {
				return err // con la petición pendiente no se elimina, pero queda guardada
			}
		}
		if t.field != "" {
			if err := s.eraseReviewText(ctx, q, project, t, len(text), who); err != nil {
				return err
			}
		} else if err := eraseBatchSummary(ctx, q, event.ID, data, who); err != nil {
			return err
		}
		out = PurgedVersion{Bytes: len(text), Agent: agent, AskedBy: askedBy}
		gone := purgados.NewSummary(project, int64(t.tx), event.CreatedAt.Time)
		if t.field != "" {
			gone = purgados.NewReview(project, t.review, t.field)
		}
		return s.Purged.Record(ctx, q, gone) // lo último antes de confirmar
	})
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	if err == nil && pending != nil {
		if pending.New {
			s.NotifyPurge(ctx, ask, who)
		}
		return PurgedVersion{}, pending
	}
	return out, err
}

// eraseReviewText vacía el texto de la fila, sus extractos en la línea de tiempo y en los avisos, y devuelve la cuota a quien lo
// escribió. Solo la llama purgeFreeText, que ya decidió que se puede.
func (s *Service) eraseReviewText(ctx context.Context, q *store.Queries, project uuid.UUID, t freeText, bytes int, who Purger) error {
	key := strconv.FormatUint(t.tx, 10)
	byID := accountOf(who)
	if t.field == ReviewBody {
		if _, err := q.PurgeReviewBody(ctx, store.PurgeReviewBodyParams{ID: t.review, ProjectID: project, PurgedBy: who.Name, PurgedByID: byID}); err != nil {
			return err
		}
		if err := q.ScrubReviewEvents(ctx, store.ScrubReviewEventsParams{ProjectID: project, SubjectKey: key, Review: t.review.String()}); err != nil {
			return err
		}
		// Los extractos de los avisos no dicen de qué revisión son: se vacían los de todas las de ese cambio.
		if err := q.ScrubReviewNotices(ctx, store.ScrubReviewNoticesParams{ProjectID: project, SubjectKey: key}); err != nil {
			return err
		}
	} else if _, err := q.PurgeReviewResolution(ctx, store.PurgeReviewResolutionParams{ID: t.review, ProjectID: project, PurgedBy: who.Name, PurgedByID: byID}); err != nil {
		return err
	}
	if t.writer.UserID == nil {
		return nil
	}
	payer, err := q.GetUser(ctx, *t.writer.UserID)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && payer.DeletedAt.Valid {
		return nil // la cuenta ya no está: a nadie
	}
	if err != nil {
		return err
	}
	return s.ReleaseIn(ctx, q, project, payer.ID, bytes)
}

// eraseBatchSummary quita el resumen de su entrada y deja quién lo eliminó y cuándo. Solo la llama purgeFreeText.
func eraseBatchSummary(ctx context.Context, q *store.Queries, event int64, data map[string]any, who Purger) error {
	delete(data, "body")
	data["body_purged"] = true
	if id := accountOf(who); id != nil {
		data["body_purged_by"] = id.String()
	}
	data["body_purged_at"] = time.Now().UTC().Format(time.RFC3339)
	b, err := json.Marshal(data)
	if err != nil {
		return err
	}
	return q.SetEventData(ctx, store.SetEventDataParams{ID: event, Data: b})
}

// accountOf es la cuenta de quien elimina; nil al volver a aplicar la lista de lo eliminado, que no la guarda.
func accountOf(who Purger) *uuid.UUID {
	if who.UserID == uuid.Nil {
		return nil
	}
	return &who.UserID
}
