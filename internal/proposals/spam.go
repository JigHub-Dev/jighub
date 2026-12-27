package proposals

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// ReasonSpam: la cerró como spam quien mantiene el proyecto. Baja la reputación interna de quien responde por ella
// (docs/diseno/COMUNIDAD.md, 6.6 y 6.8) y solo la reabre una persona con ese permiso, que le devuelve los puntos.
const ReasonSpam = "spam"

// spamWeight es lo que resta, lo mismo que un comentario marcado como spam.
const spamWeight = -10

// CloseAsSpam cierra como spam una propuesta ajena. Moderar es de personas.
func (s *Service) CloseAsSpam(ctx context.Context, p store.Project, u store.User, number int, note string) error {
	if u.Kind == "agent" {
		return diTexto(textos.RevisionTroncoSpamSoloPersona)
	}
	if err := s.still(ctx, u.ID, authz.ProjectSettings, authz.ProjectRes(p)); err != nil {
		return err
	}
	pr, err := s.Get(ctx, p, number)
	if err != nil {
		return err
	}
	if s.ActsForAuthor(ctx, u.ID, pr) {
		return diTexto1(textos.RevisionTroncoSpamPropia, number)
	}
	if err := s.Close(ctx, p, u, number, ReasonSpam, note); err != nil {
		return err
	}
	if root, ok := s.spamRoot(ctx, p, number); ok {
		_ = s.community.AddMark(ctx, root, "propuesta-spam", spamWeight, &p.ID, fmt.Sprintf("#%d", number), "Propuesta cerrada como spam", &u.ID) // idioma: no (nota que se guarda con la marca)
	}
	return nil
}

// spamRoot es en quién cuenta la marca: la persona que responde por el agente o, si no la hay, quien propuso.
func (s *Service) spamRoot(ctx context.Context, p store.Project, number int) (uuid.UUID, bool) {
	if s.community == nil {
		return uuid.Nil, false
	}
	row, err := s.q.GetProposal(ctx, store.GetProposalParams{ProjectID: p.ID, Number: int32(number)})
	if err != nil || row.AuthorID == nil {
		return uuid.Nil, false
	}
	if row.ResponsibleID != nil {
		return *row.ResponsibleID, true
	}
	return *row.AuthorID, true
}

// unmarkSpam quita la marca de una propuesta que se reabrió.
func (s *Service) unmarkSpam(ctx context.Context, p store.Project, number int) {
	if root, ok := s.spamRoot(ctx, p, number); ok {
		_ = s.community.RemoveProposalSpamMark(ctx, root, p.ID, fmt.Sprintf("#%d", number))
	}
}
