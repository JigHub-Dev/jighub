package mcpsrv

// Conversaciones con comentarios nuevos, en MCP.

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type unreadInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
}

func registerUnread(srv *mcp.Server, s *session) {
	add(srv, "unread_conversations", "Conversaciones con novedades", "Los issues, propuestas y discusiones de un proyecto que ya visitaste y tienen comentarios nuevos. Léelos con new_comments.", true, s.unreadConversations)
}

func (s *session) unreadConversations(ctx context.Context, in unreadInput) (string, error) {
	path, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var d struct {
		Conversations []struct {
			Kind   string `json:"kind"`
			Number int    `json:"number"`
			New    int    `json:"new_comments"`
		} `json:"conversations"`
		Truncated bool `json:"truncated"`
	}
	if err := s.get(ctx, path+"/unseen", &d); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if len(d.Conversations) == 0 {
		t.line("Nada nuevo en lo que has visitado.")
		return t.finish(), nil
	}
	for _, c := range d.Conversations {
		t.line("%s #%d: %d sin ver", c.Kind, c.Number, c.New)
	}
	if d.Truncated {
		t.line("Hay más: salen %d (el tope). Las siguientes salen según abras estas.", len(d.Conversations))
	}
	return t.finish(), nil
}
