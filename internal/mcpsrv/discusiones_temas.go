package mcpsrv

// Seguir las discusiones de una categoría o de una etiqueta desde MCP: se cambia con set_subscription y se lee con list_subscriptions.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
)

func (s *session) followCategory(ctx context.Context, base, slug, state string) (string, error) {
	slug = strings.TrimSpace(slug)
	if slug == "" || slug == "." || slug == ".." {
		return "", errors.New("«category» es el slug de la categoría")
	}
	path := base + "/discussion-categories/" + url.PathEscape(slug) + "/follow"
	switch state {
	case "subscribed":
		return "Te avisaremos de las discusiones nuevas de esa categoría.", s.call(ctx, http.MethodPut, path, nil, nil)
	case "none":
		return "Ya no sigues esa categoría.", s.call(ctx, http.MethodDelete, path, nil, nil)
	}
	return "", errors.New("con category, state es subscribed o none")
}

func (s *session) followLabel(ctx context.Context, base, label, state string) (string, error) {
	label = strings.TrimSpace(label)
	if label == "" || label == "." || label == ".." {
		return "", errors.New("«label» es el nombre de la etiqueta")
	}
	path := base + "/discussion-labels/" + url.PathEscape(label) + "/follow"
	switch state {
	case "subscribed":
		return "Te avisaremos de las discusiones que lleven esa etiqueta.", s.call(ctx, http.MethodPut, path, nil, nil)
	case "none":
		return "Ya no sigues esa etiqueta.", s.call(ctx, http.MethodDelete, path, nil, nil)
	}
	return "", errors.New("con label, state es subscribed o none")
}

func (s *session) listDiscussionFollows(ctx context.Context, project string, ti textInput) (string, error) {
	base, err := projectPath(project)
	if err != nil {
		return "", err
	}
	var out struct {
		Data []struct {
			Kind string `json:"kind"`
			Key  string `json:"key"`
			Name string `json:"name"`
		} `json:"data"`
	}
	if err := s.get(ctx, base+"/discussion-follows", &out); err != nil {
		return "", err
	}
	t := newText(ctx, ti)
	if len(out.Data) == 0 {
		t.line("No sigues nada en las discusiones de ese proyecto.")
		return t.finish(), nil
	}
	t.open()
	for _, f := range out.Data {
		kind := "categoría"
		if f.Kind == "label" {
			kind = "etiqueta"
		}
		t.line("- %s %s · %s", kind, t.inline(f.Key, 60), t.inline(f.Name, 80))
	}
	t.close()
	return t.finish(), nil
}
