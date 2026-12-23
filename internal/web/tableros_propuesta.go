package web

// La regla de tablero «al proponer» (docs/TABLEROS.md, «Automatización»): se abre una propuesta con `fixes #N` y el issue pasa
// a la opción que diga cada tablero, como «En revisión».

import (
	"context"

	"github.com/google/uuid"
	"log/slog"

	"jighub/internal/store"
)

func (s *Server) wireBoardProposals() {
	s.props.OnOpened = func(ctx context.Context, p store.Project, number int) {
		s.enqueueAffected(ctx, p, number) // aviso_afectados.go
		if err := s.boardsProposed(ctx, p, number); err != nil {
			slog.Warn("tableros: no se aplicó la regla al proponer", "proyecto", p.Slug, "propuesta", number, "error", err)
		}
	}
}

// boardsProposed cuenta solo los issues del mismo proyecto que quien propone podría cerrar: escribir «fixes #N» no basta para
// mover en un tablero el trabajo de otros, y lo de otro proyecto se vería en tableros de quien no lee este.
func (s *Server) boardsProposed(ctx context.Context, p store.Project, number int) error {
	pr, err := s.props.Get(ctx, p, number)
	if err != nil || pr.Draft || pr.Author.ID == uuid.Nil {
		return err
	}
	author, err := s.q.GetUser(ctx, pr.Author.ID)
	if err != nil {
		return err
	}
	text, err := s.props.MergeText(ctx, p, pr)
	if err != nil {
		return err
	}
	list, err := s.issues.Cierres(ctx, s.props.Project(ctx, p), author, text)
	if err != nil {
		return err
	}
	for _, c := range list {
		if c.ProjectID != p.ID || !c.May {
			continue
		}
		if err := s.boards.svc.OnIssueProposed(ctx, p.ID, c.Number); err != nil {
			return err
		}
	}
	return nil
}
