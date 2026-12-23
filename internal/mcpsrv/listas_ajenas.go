package mcpsrv

// public_lists: las listas públicas y lo destacado de otra cuenta, o las listas de una organización. Todo lo decide /api/v1.

import (
	"context"
	"net/url"
	"strings"
)

type publicListsInput struct {
	Handle string `json:"handle" jsonschema:"el nombre de la persona, del agente o (con org) de la organización, sin @"`
	Org    bool   `json:"org,omitempty" jsonschema:"true: handle es una organización"`
	textInput
}

type publicListsView struct {
	Data []struct {
		Name        string   `json:"name"`
		Description string   `json:"description"`
		Projects    []string `json:"projects"`
	} `json:"data"`
}

func (s *session) publicLists(ctx context.Context, in publicListsInput) (string, error) {
	name, err := accountName(in.Handle)
	if err != nil {
		return "", err
	}
	base := "/api/v1/users/" + name
	if in.Org {
		if base, err = orgPath(strings.TrimPrefix(strings.TrimSpace(in.Handle), "@")); err != nil {
			return "", err
		}
	}
	var lists publicListsView
	if err := s.get(ctx, base+"/lists", &lists); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("Listas públicas: %d", len(lists.Data))
	if len(lists.Data) > 0 {
		t.open()
		for _, x := range lists.Data {
			t.line("- %s: %s", t.inline(x.Name, 80), t.inline(x.Description, 200))
			for _, p := range x.Projects {
				t.line("  %s", t.inline(p, 100))
			}
		}
		t.close()
	}
	if in.Org {
		return t.finish(), nil
	}
	var stars page[struct {
		Project     string `json:"project"`
		Description string `json:"description"`
	}]
	if err := s.get(ctx, base+"/starred?"+url.Values{"limit": {"50"}}.Encode(), &stars); err != nil {
		return "", err
	}
	t.line("Destacados que puedes leer (los últimos): %d", len(stars.Data))
	if len(stars.Data) > 0 {
		t.open()
		for _, x := range stars.Data {
			t.line("- %s %s", t.inline(x.Project, 100), t.inline(x.Description, 120))
		}
		t.close()
	}
	return t.finish(), nil
}
