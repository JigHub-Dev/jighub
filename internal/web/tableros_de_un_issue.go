package web

// El panel «Tableros» de un issue: los tableros que quien mira puede leer donde está puesto, con sus valores.

import (
	"context"
	"strings"

	"jighub/internal/boards"
	"jighub/internal/store"
)

// IssueBoardLink es un tablero en el panel del issue.
type IssueBoardLink struct {
	Href, Title, Values string
}

// issueBoardLinks son los tableros del issue que u puede leer. Ante un fallo, ninguno: el issue se lee igual.
func (s *Server) issueBoardLinks(ctx context.Context, ref ProjectRef, u *store.User, number int) []IssueBoardLink {
	if s.boards.svc == nil {
		return nil
	}
	list, err := s.boards.svc.IssueBoards(ctx, ref.Org.ID, ref.Project.ID, number)
	if err != nil {
		return nil
	}
	actor, acc := actorOf(u), s.boardAccess()
	var out []IssueBoardLink
	for _, x := range list {
		if x.Archived || !acc.CanRead(ctx, actor, x.Board) || s.hiddenPublicBoard(ctx, ref.Org, x.Board, u) {
			continue
		}
		out = append(out, IssueBoardLink{Href: x.Board.Path(ref.Org.Slug), Title: x.Board.Title, Values: issueValues(x.Values)})
	}
	return out
}

func issueValues(vs []boards.IssueValue) string {
	parts := make([]string, 0, len(vs))
	for _, v := range vs {
		parts = append(parts, v.Field+": "+v.Value)
	}
	return strings.Join(parts, " · ")
}
