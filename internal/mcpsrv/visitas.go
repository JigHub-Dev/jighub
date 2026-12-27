package mcpsrv

// Lo nuevo de una conversación desde la última visita, en MCP.

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerVisits(srv *mcp.Server, s *session) {
	add(srv, "new_comments", "Lo nuevo de una conversación", "Los comentarios de otros en un issue, propuesta o discusión desde tu última visita. Para retomar sin releerlo todo. No mueve la marca: usa mark_conversation_seen cuando los hayas atendido.", true, s.newComments)
	add(srv, "mark_conversation_seen", "Dar por vista una conversación", "Apunta que ya viste todo lo que hay en la conversación; new_comments contará desde aquí. Con all y kind discussion, todas las discusiones del proyecto.", false, s.markConversationSeen)
}

type markSeenInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Kind    string `json:"kind" jsonschema:"issue, proposal o discussion"`
	Number  int    `json:"number,omitempty" jsonschema:"número de la conversación; sin él solo con all"`
	All     bool   `json:"all,omitempty" jsonschema:"true, solo con kind discussion: todas las discusiones del proyecto"`
}

func visitPath(in summaryRefInput) (string, error) {
	path, err := summaryPath(in)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(path, "/summary") + "/visit", nil
}

func (s *session) newComments(ctx context.Context, in summaryGetInput) (string, error) {
	path, err := visitPath(in.summaryRefInput)
	if err != nil {
		return "", err
	}
	var d struct {
		LastSeenAt *time.Time       `json:"last_seen_at"`
		New        int              `json:"new_comments"`
		Comments   []summaryComment `json:"comments"`
	}
	if err := s.get(ctx, path, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if d.LastSeenAt == nil {
		t.line("No la habías visitado: léela entera (read_for_summary) y márcala con mark_conversation_seen.")
		return t.finish(), nil
	}
	t.line("Comentarios nuevos desde %s: %d.", d.LastSeenAt.Format("2006-01-02 15:04"), d.New)
	if len(d.Comments) == 0 {
		return t.finish(), nil
	}
	t.open()
	for _, c := range d.Comments {
		who := t.inline(c.Author, 80)
		if c.Agent {
			who += " (agente)"
		}
		t.line("--- %s:", who)
		t.markdown(c.Body, 6000)
	}
	return t.finish(), nil
}

func (s *session) markConversationSeen(ctx context.Context, in markSeenInput) (string, error) {
	var path string
	var err error
	switch {
	case !in.All:
		path, err = visitPath(summaryRefInput{Project: in.Project, Kind: in.Kind, Number: in.Number})
	case in.Kind != "discussion" || in.Number != 0:
		err = errors.New("«all» vale solo con kind discussion y sin «number»")
	default:
		if path, err = projectPath(in.Project); err == nil {
			path += "/discussions/visit-all"
		}
	}
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodPost, path, nil, nil); err != nil {
		return "", err
	}
	return s.dice("Apuntado."), nil
}
