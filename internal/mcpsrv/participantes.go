package mcpsrv

// Quién participa en una conversación, en MCP.

import (
	"context"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerParticipants(srv *mcp.Server, s *session) {
	add(srv, "conversation_participants", "Quién participa", "Quién abrió un issue, propuesta o discusión, quién comentó y quién dio un veredicto. Úsalo para saber a quién preguntar o avisar.", true, s.participants)
}

func (s *session) participants(ctx context.Context, in summaryGetInput) (string, error) {
	path, err := summaryPath(in.summaryRefInput)
	if err != nil {
		return "", err
	}
	var d struct {
		Participants []struct {
			Handle   string `json:"handle"`
			Kind     string `json:"kind"`
			Author   bool   `json:"author"`
			Reviewed bool   `json:"reviewed"`
			Comments int    `json:"comments"`
		} `json:"participants"`
	}
	if err := s.get(ctx, strings.TrimSuffix(path, "/summary")+"/participants", &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Participants) == 0 {
		t.line("Nadie participa todavía.")
		return t.finish(), nil
	}
	t.open()
	for _, p := range d.Participants {
		var marks []string
		if p.Kind == "agent" {
			marks = append(marks, "agente")
		}
		if p.Author {
			marks = append(marks, "la abrió")
		}
		if p.Reviewed {
			marks = append(marks, "dio veredicto")
		}
		t.line("- %s (%scomentarios: %d)", t.inline(p.Handle, 80), strings.Join(append(marks, ""), ", "), p.Comments)
	}
	return t.finish(), nil
}
