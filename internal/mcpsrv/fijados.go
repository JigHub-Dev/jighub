package mcpsrv

// El comentario fijado de una conversación, en MCP.

import (
	"context"
	"net/http"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type pinInput struct {
	summaryRefInput
	CommentID string `json:"comment_id,omitempty" jsonschema:"el id del comentario a fijar"`
	Remove    bool   `json:"remove,omitempty" jsonschema:"true: quitar el fijado"`
}

func registerPins(srv *mcp.Server, s *session) {
	add(srv, "pinned_comment", "Comentario fijado", "El comentario fijado arriba de un issue, propuesta o discusión, si lo hay. Suele ser la respuesta o el acuerdo.", true, s.pinnedComment)
	add(srv, "pin_comment", "Fijar un comentario", "Fija un comentario arriba de la conversación, o quita el fijado con remove. Pide project.land.", false, s.pinComment)
}

func pinPath(in summaryRefInput) (string, error) {
	path, err := summaryPath(in)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(path, "/summary") + "/pin", nil
}

func (s *session) pinnedComment(ctx context.Context, in summaryGetInput) (string, error) {
	path, err := pinPath(in.summaryRefInput)
	if err != nil {
		return "", err
	}
	var d struct {
		Pin *struct {
			CommentID string `json:"comment_id"`
			Author    string `json:"author"`
			Body      string `json:"body"`
			PinnedBy  string `json:"pinned_by"`
		} `json:"pin"`
	}
	if err := s.get(ctx, path, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if d.Pin == nil {
		t.line("No hay ningún comentario fijado.")
		return t.finish(), nil
	}
	t.line("Fijado: comentario %s.", d.Pin.CommentID)
	t.open()
	t.line("%s, fijado por %s:", t.inline(d.Pin.Author, 80), t.inline(d.Pin.PinnedBy, 80))
	t.markdown(d.Pin.Body, 6000)
	return t.finish(), nil
}

func (s *session) pinComment(ctx context.Context, in pinInput) (string, error) {
	path, err := pinPath(in.summaryRefInput)
	if err != nil {
		return "", err
	}
	if in.Remove {
		if err := s.call(ctx, http.MethodDelete, path, nil, nil); err != nil {
			return "", err
		}
		return s.dice("Fijado quitado."), nil
	}
	if err := s.call(ctx, http.MethodPut, path, map[string]any{"comment_id": in.CommentID}, nil); err != nil {
		return "", err
	}
	return s.dice("Fijado.") + s.deshacer(s.dice("pin_comment con remove=true lo quita")), nil
}
