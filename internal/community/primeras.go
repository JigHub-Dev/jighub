package community

// La discusión nueva de quien nunca ha participado espera en la cola de primera contribución (conv/retencion.go): no se crea, no
// toma número, no cuenta y no avisa hasta que una persona que mantiene la aprueba. Sus comentarios ya los retiene conv.

import (
	"context"
	"strings"

	"jighub/internal/conv"
)

// FirstPosts es esa cola; la cumple conv.Service.
type FirstPosts interface {
	Holds(ctx context.Context, p conv.Project, actor conv.Actor) (bool, error)
	Hold(ctx context.Context, p conv.Project, actor conv.Actor, h conv.Held) error
}

// holdDiscussion deja en espera, si toca, la discusión ya comprobada que pide in, y devuelve entonces un *conv.HeldError (o por
// qué no cabe en la cola). No espera la de quien mantiene. La de una versión la abre solo quien mantiene.
func (s *Service) holdDiscussion(ctx context.Context, in NewDiscussion, title string, options []string) error {
	if s.First == nil || in.IsMaintainer {
		return nil
	}
	org, err := s.q.GetOrg(ctx, in.Project.OrgID)
	if err != nil {
		return err
	}
	p := conv.Project{ID: in.Project.ID, OrgID: in.Project.OrgID, OrgSlug: org.Slug, Slug: in.Project.Slug}
	actor := conv.User(in.Author.ID, in.Author.Handle)
	if in.Author.Kind == "agent" {
		actor.Kind = "agent"
	}
	if held, err := s.First.Holds(ctx, p, actor); err != nil || !held {
		return err
	}
	return s.First.Hold(ctx, p, actor, conv.Held{Kind: conv.HeldKindDiscussion, Title: title,
		Body:  strings.ReplaceAll(strings.TrimSpace(in.Body), "\r\n", "\n"),
		Extra: conv.HeldExtra{Discussion: &conv.HeldDiscussion{Category: in.Category, Options: options, Closes: in.PollCloses, Multiple: in.PollMultiple}}})
}
