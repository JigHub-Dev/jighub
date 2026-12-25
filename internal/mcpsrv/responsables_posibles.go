package mcpsrv

import (
	"context"
	"net/url"
)

type assigneesInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Search  string `json:"search,omitempty" jsonschema:"cómo empieza el nombre de usuario o el nombre visible"`
	Cursor  string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
}

func (s *session) listAssignees(ctx context.Context, in assigneesInput) (string, error) {
	path, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path += "/assignees"
	q := url.Values{}
	for k, v := range map[string]string{"q": in.Search, "cursor": in.Cursor} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	var pg struct {
		Data []struct {
			Handle string `json:"handle"`
			Name   string `json:"display_name"`
			Kind   string `json:"kind"`
		} `json:"data"`
		Next string `json:"next_cursor"`
	}
	if err := s.get(ctx, path, &pg); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if len(pg.Data) == 0 {
		t.line("Nadie cumple eso.")
	} else {
		t.foreign(func() {
			for _, m := range pg.Data {
				t.line("@%s %s %s", m.Handle, m.Kind, t.inline(m.Name, 80))
			}
		})
	}
	if pg.Next != "" {
		t.line("Hay más: cursor %s", pg.Next)
	}
	return t.finish(), nil
}
