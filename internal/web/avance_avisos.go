package web

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/store"
)

// stuckResponders son los miembros de cp que responden por la cuenta account (issues.Service.StuckResponders): la persona, si
// lo dijo con su token; si es un agente, su responsable o, si es de una organización, quienes hoy administran sus agentes. El
// mismo criterio que «me toca revisar».
func (s *Server) stuckResponders(ctx context.Context, cp conv.Project, account uuid.UUID) ([]uuid.UUID, error) {
	// Se pregunta por otras personas: sin la sesión de quien llama.
	ctx = authz.WithSession(ctx, nil)
	p, err := s.q.GetProjectByID(ctx, cp.ID)
	if err != nil {
		return nil, err
	}
	u, err := s.q.GetUser(ctx, account)
	if err != nil {
		return nil, err
	}
	var candidates []uuid.UUID
	switch {
	case u.Kind != "agent":
		candidates = []uuid.UUID{u.ID}
	case u.ResponsibleUserID != nil:
		candidates = []uuid.UUID{*u.ResponsibleUserID}
	case u.ResponsibleOrgID != nil:
		var rows []store.ListOrgMemberIDsRow
		// El agente puede ser de otra organización que la del proyecto.
		err := db.Seeing(ctx, *u.ResponsibleOrgID, "avisos: quién responde por un agente de otra organización", func(ctx context.Context) (err error) { // idioma: no
			rows, err = s.q.ListOrgMemberIDs(ctx, *u.ResponsibleOrgID)
			return err
		})
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			ok, err := s.authz.RespondsFor(ctx, r.UserID, u)
			if err != nil {
				return nil, err
			}
			if ok {
				candidates = append(candidates, r.UserID)
			}
		}
	}
	var out []uuid.UUID
	for _, id := range candidates {
		person, err := s.q.GetUser(ctx, id)
		if err != nil {
			return nil, err
		}
		// Un fallo al comprobarlo no es un «no»: el aviso sale una vez por atasco y quien llama lo reintenta.
		member, err := s.authz.Membership(ctx, authz.ActorOf(person), authz.ProjectRes(p))
		if err != nil {
			return nil, err
		}
		if member {
			out = append(out, id)
		}
	}
	return out, nil
}
