package proposals

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// ErrNotYourReviewRequest: un agente intentó retirar una petición de revisión que no hizo él ni va dirigida a él (DropReview).
var ErrNotYourReviewRequest = errors.New("un agente solo retira las peticiones de revisión que hizo él o que le hicieron a él: esta la retira quien la pidió o una persona con permiso")

// Pedir a alguien que revise una propuesta. No bloquea ni aprueba nada: le llega el aviso y la ve marcada hasta que comente.
// Quién puede pedirlo y a quién se le puede pedir lo decide quien llama con authz.

// MaxReviewRequests son las personas a las que se puede pedir que revisen una propuesta.
const MaxReviewRequests = 10

// ReviewRequest es una petición de revisión.
type ReviewRequest struct {
	UserID   uuid.UUID
	Handle   string
	Kind     string // user | agent
	At       time.Time
	Answered bool // comentó después de que se le pidiera
	// By es quien la pidió; uuid.Nil si esa cuenta ya no existe.
	By uuid.UUID
}

// ProposalRef dice una propuesta de un proyecto.
type ProposalRef struct {
	Project uuid.UUID
	Number  int
}

// ReviewRequests son las peticiones de una propuesta, las más viejas primero.
func (s *Service) ReviewRequests(ctx context.Context, p store.Project, number int) ([]ReviewRequest, error) {
	rows, err := s.q.ListProposalReviewRequests(ctx, store.ListProposalReviewRequestsParams{ProjectID: p.ID, Number: int32(number)})
	if err != nil {
		return nil, err
	}
	out := make([]ReviewRequest, 0, len(rows))
	for _, r := range rows {
		it := ReviewRequest{UserID: r.UserID, Handle: r.Handle, Kind: r.Kind, At: r.CreatedAt.Time, Answered: r.Answered}
		if r.RequestedBy != nil {
			it.By = *r.RequestedBy
		}
		out = append(out, it)
	}
	return out, nil
}

// AskReview pide a target que revise la propuesta abierta pr y le avisa. asked es false si ya estaba pendiente: no se repite
// el aviso. Volver a pedírselo a quien ya comentó la deja pendiente otra vez.
func (s *Service) AskReview(ctx context.Context, p store.Project, pr Proposal, asker, target store.User) (asked bool, err error) {
	if pr.State != StateOpen {
		return false, fail("La propuesta #%d no está abierta.", pr.Number)
	}
	if target.ID == pr.Author.ID {
		return false, fail("Quien propuso no puede revisarse a sí mismo.")
	}
	have, err := s.ReviewRequests(ctx, p, pr.Number)
	if err != nil {
		return false, err
	}
	known, by := false, asker.ID
	for _, r := range have {
		if r.UserID != target.ID {
			continue
		}
		if !r.Answered {
			return false, nil
		}
		known = true
		if asker.Kind == "agent" { // volver a pedirla no le hace suya la de otra cuenta: así no la puede retirar (DropReview)
			by = r.By
		}
	}
	if !known && len(have) >= MaxReviewRequests {
		return false, badField(campoerr.Dato{Field: "user", Expected: "personas a las que pedir", Max: MaxReviewRequests}, "Una propuesta admite pedir revisión a %d personas como mucho.", MaxReviewRequests)
	}
	if err := s.q.UpsertProposalReviewRequest(ctx, store.UpsertProposalReviewRequestParams{ProjectID: p.ID, Number: int32(pr.Number), UserID: target.ID, RequestedBy: by}); err != nil {
		return false, err
	}
	s.follow(ctx, p, pr.Number, target.ID, conv.ReasonAssigned)
	s.conv.Tell(ctx, Subject(s.cp(ctx, p), pr.Number), convActor(asker), "proposal_review_requested", map[string]any{"who": target.Handle, "kind": target.Kind})
	return true, s.conv.NotifyProposalReviewRequest(ctx, Subject(s.cp(ctx, p), pr.Number), target.ID, convActor(asker), pr.Title)
}

// DropReview retira la petición hecha a esa persona. removed es false si no la había. Quién puede lo decide quien llama; un
// agente, además, solo las que hizo él o van dirigidas a él (ErrNotYourReviewRequest), por cualquier ruta.
func (s *Service) DropReview(ctx context.Context, p store.Project, number int, userID uuid.UUID, by authz.Actor) (removed bool, err error) {
	if by.Kind == "agent" && by.ID != userID {
		have, err := s.ReviewRequests(ctx, p, number)
		if err != nil {
			return false, err
		}
		for _, r := range have {
			if r.UserID == userID && r.By != by.ID {
				return false, ErrNotYourReviewRequest
			}
		}
	}
	n, err := s.q.DeleteProposalReviewRequest(ctx, store.DeleteProposalReviewRequestParams{ProjectID: p.ID, Number: int32(number), UserID: userID})
	if err != nil || n == 0 {
		return false, err
	}
	// A quién se le deja de pedir, para webhooks y eventos. Ya está quitada: si la cuenta no se puede leer, solo falta el aviso.
	if u, err := s.q.GetUser(ctx, userID); err == nil {
		who := conv.User(by.ID, by.Handle)
		if by.Kind == "agent" {
			who.Kind = "agent"
		}
		s.conv.Tell(ctx, Subject(s.cp(ctx, p), number), who, "proposal_review_request_removed", map[string]any{"who": u.Handle, "kind": u.Kind})
	}
	return true, nil
}

// AskedOf son las propuestas abiertas de esos proyectos que esperan la revisión de esa persona.
func (s *Service) AskedOf(ctx context.Context, userID uuid.UUID, projects []uuid.UUID) (map[ProposalRef]bool, error) {
	out := map[ProposalRef]bool{}
	if len(projects) == 0 {
		return out, nil
	}
	rows, err := s.q.ListProposalReviewsAskedOf(ctx, store.ListProposalReviewsAskedOfParams{UserID: userID, ProjectIds: projects})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[ProposalRef{Project: r.ProjectID, Number: int(r.Number)}] = true
	}
	return out, nil
}
