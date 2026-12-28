package proposals

import (
	"context"
	"errors"
	"slices"

	"github.com/google/uuid"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Revisión exigida (reglas de organización, docs/diseno/reglas-de-organizacion.md): la propuesta la une una persona que no puso
// nada en ella. Lo demás que entraría a principal lo corta internal/jigd (revision.go).

// ReviewOwn es la negativa a quien intenta unir lo suyo en un proyecto que exige revisión.
const ReviewOwn = "Este proyecto exige revisión: una propuesta la une una persona que no puso nada en ella (no la escribió ni editó, ni lo hizo un agente suyo). No se unió: pídeselo a otra persona con permiso de escritura." // idioma: no (se dice con RevisionExigidaPropia)

func (s *Service) reviewRequired(ctx context.Context, p store.Project) (bool, error) {
	held, err := s.q.ListJigProjectsRequiringReview(rls.Maintenance(ctx, "revisión exigida: alguna fila de ese proyecto de jig la pide"), []string{p.JigdProject}) // idioma: no (motivo de mantenimiento, para el registro)
	return len(held) > 0, err
}

// ReviewVeto dice por qué la revisión exigida no deja a merger unir pr; "" si no se lo impide. Es la regla que aplica Merge
// (underReview), para no ofrecer lo que se va a negar. Los permisos los mira quien llama.
func (s *Service) ReviewVeto(ctx context.Context, p store.Project, merger store.User, pr Proposal) (string, error) {
	_, err := s.underReview(ctx, p, merger, pr)
	var no *Error
	if errors.As(err, &no) {
		return no.Msg, nil
	}
	return "", err
}

// maxReviewScan acota cuántas abiertas se miran una a una al armar «por revisar»; las más antiguas salen sin mirar.
const maxReviewScan = 500

// vetoedToReview son las que «por revisar» enseñaría de esos proyectos y la revisión exigida no deja unir a me.
func (s *Service) vetoedToReview(ctx context.Context, projects []uuid.UUID, me uuid.UUID) ([]uuid.UUID, error) {
	held := map[uuid.UUID]store.Project{}
	var ids []uuid.UUID
	all, err := s.q.ListProjectsByID(ctx, projects)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(all))
	for i, p := range all {
		names[i] = p.JigdProject
	}
	// Una sola consulta para todos: la misma que reviewRequired hace para uno.
	required, err := s.q.ListJigProjectsRequiringReview(rls.Maintenance(ctx, "revisión exigida: alguna fila de ese proyecto de jig la pide"), names)
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		if slices.Contains(required, p.JigdProject) {
			held[p.ID], ids = p, append(ids, p.ID)
		}
	}
	out := []uuid.UUID{} // nunca nil: la consulta compara contra la lista
	if len(ids) == 0 {
		return out, nil
	}
	merger, err := s.q.GetUser(ctx, me)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListProposalsAcross(ctx, store.ListProposalsAcrossParams{ProjectIds: ids, State: StateOpen, ToReview: true, Me: me,
		ExceptIds: out, MaxRows: maxReviewScan})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		veto, err := s.ReviewVeto(ctx, held[r.Proposal.ProjectID], merger, fromRow(r.Proposal))
		if err != nil {
			return nil, err
		}
		if veto != "" {
			out = append(out, r.Proposal.ID)
		}
	}
	return out, nil
}

// underReview devuelve la petición marcada para jig si merger puede unir pr. Sin la regla la deja como está.
func (s *Service) underReview(ctx context.Context, p store.Project, merger store.User, pr Proposal) (context.Context, error) {
	need, err := s.reviewRequired(ctx, p)
	if err != nil || !need {
		return ctx, err
	}
	if merger.Kind == "agent" {
		return ctx, diTexto(textos.RevisionTroncoRevisionExigidaAgente)
	}
	own, err := approvals.ActsForAuthor(ctx, s.q, merger.ID, pr.Author.ID)
	if err != nil {
		return ctx, err // ante la duda, no se une
	}
	if own {
		return ctx, diTexto(textos.RevisionTroncoRevisionExigidaPropia)
	}
	put, err := (&approvals.Service{Q: s.q}).OwnProposal(ctx, p, authz.ActorOf(merger), pr.Number)
	if err != nil {
		return ctx, err
	}
	if put {
		// La excepción de quien sugirió cubre también la unión, en persona: con su visto bueno por ella, une (excepcion.go).
		actor := actorFor(ctx, merger)
		if actor.Token == nil {
			if ok, err := s.approvedBySuggestion(ctx, p, merger, pr); err != nil {
				return ctx, err
			} else if ok {
				return jigd.Reviewed(ctx), nil
			}
		}
		x, err := s.SuggesterException(ctx, p, actor, pr)
		if err != nil {
			return ctx, err
		}
		if x.Allowed || x.NeedsWeb {
			return ctx, diTexto(textos.RevisionTroncoRevisionExigidaSugirio)
		}
		return ctx, diTexto(textos.RevisionTroncoRevisionExigidaPropia)
	}
	return jigd.Reviewed(ctx), nil
}
