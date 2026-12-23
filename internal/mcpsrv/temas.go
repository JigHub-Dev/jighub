package mcpsrv

// Temas: cuáles hay y se mueven, y seguirlos. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type listTopicsInput struct {
	Followed bool `json:"followed,omitempty" jsonschema:"true: solo los que sigues"`
	cursorInput
	textInput
}

type followTopicInput struct {
	Topic    string `json:"topic" jsonschema:"el tema, como lo da list_topics"`
	Unfollow bool   `json:"unfollow,omitempty" jsonschema:"true: dejar de seguirlo"`
}

func registerTopics(srv *mcp.Server, s *session) {
	add(srv, "list_topics", "Temas", "Temas de proyectos públicos; followed, los que sigues (user.community). Sus proyectos, explore_projects.", true, s.listTopics)
	add(srv, "follow_topic", "Seguir un tema", "Sigue un tema (con unfollow, deja de seguirlo): sus proyectos públicos nuevos salen en tu Actividad. Pide user.community.", false, s.followTopic)
}

func (s *session) listTopics(ctx context.Context, in listTopicsInput) (string, error) {
	path := "/api/v1/topics?limit=50"
	if in.Followed {
		path = "/api/v1/user/topics?limit=50"
	}
	var list page[struct {
		Topic         string `json:"topic"`
		Projects      int    `json:"projects"`
		Organizations int    `json:"organizations"`
		Moving        int    `json:"moving"`
	}]
	if err := s.get(ctx, withCursor(path, in.Cursor), &list); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(list.Data) == 0 {
		t.line("No hay temas.")
		return t.finish(), nil
	}
	t.open()
	for _, x := range list.Data {
		if in.Followed {
			t.line("- %s", t.inline(x.Topic, 40))
			continue
		}
		t.line("- %s (proyectos: %d, organizaciones: %d, en verde esta semana: %d)", t.inline(x.Topic, 40), x.Projects, x.Organizations, x.Moving)
	}
	t.close()
	list.more(t)
	return t.finish(), nil
}

func (s *session) followTopic(ctx context.Context, in followTopicInput) (string, error) {
	topic := strings.ToLower(strings.TrimSpace(in.Topic))
	if topic == "" || topic == "." || topic == ".." {
		return "", errors.New("di qué tema en topic")
	}
	method, done := http.MethodPut, "Sigues el tema."
	if in.Unfollow {
		method, done = http.MethodDelete, "Ya no sigues el tema."
	}
	if err := s.call(ctx, method, "/api/v1/user/topics/"+url.PathEscape(topic), nil, nil); err != nil {
		return "", err
	}
	return done, nil
}
