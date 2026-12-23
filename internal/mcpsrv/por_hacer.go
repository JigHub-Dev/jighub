package mcpsrv

// code_todos: los TODO y FIXME del código con quién los escribió (internal/api/por_hacer.go).

import (
	"context"
	"net/url"
	"strconv"
	"strings"
)

type codeTodosInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Path    string `json:"path,omitempty" jsonschema:"solo una carpeta o un archivo"`
	Tag     string `json:"tag,omitempty" jsonschema:"TODO o FIXME; sin él, las dos"`
	Change  int    `json:"change,omitempty" jsonschema:"el @N que se mira; sin él, la punta"`
	Trunk   string `json:"trunk,omitempty" jsonschema:"otro tronco (sin él, principal); change es entonces un @N suyo"`
	Page    int    `json:"page,omitempty" jsonschema:"desde 1; 40 líneas por página"`
	textInput
}

func (s *session) codeTodos(ctx context.Context, in codeTodosInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if v := strings.TrimSpace(in.Path); v != "" {
		q.Set("path", v)
	}
	if v := strings.TrimSpace(in.Tag); v != "" {
		q.Set("tag", v)
	}
	ref, err := refArg(in.Change)
	if err != nil {
		return "", err
	}
	if ref != "" {
		q.Set("ref", ref)
	}
	trunk := strings.TrimSpace(in.Trunk)
	if trunk != "" {
		q.Set("trunk", trunk)
	}
	if in.Page > 1 {
		q.Set("page", strconv.Itoa(in.Page))
	}
	var out struct {
		Tx    uint64 `json:"tx"`
		Total int    `json:"total"`
		Page  int    `json:"page"`
		Pages int    `json:"pages"`
		More  bool   `json:"more"`
		Part  bool   `json:"partial"`
		Items []struct {
			Path  string `json:"path"`
			Line  int    `json:"line"`
			Text  string `json:"text"`
			Tx    uint64 `json:"tx"`
			Agent string `json:"agent"`
			Human string `json:"human"`
		} `json:"items"`
	}
	if err := s.get(ctx, base+"/todos?"+q.Encode(), &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	at := ""
	if trunk != "" && trunk != "principal" {
		at = t.inline(trunk, 80)
	}
	t.line("%d líneas con TODO o FIXME en %s@%d (página %d de %d).", out.Total, at, out.Tx, out.Page, out.Pages)
	if len(out.Items) > 0 {
		t.open() // lo escribió quien hizo el código
		for _, it := range out.Items {
			who := ""
			if it.Tx > 0 {
				who = " · @" + strconv.FormatUint(it.Tx, 10) + " " + t.inline(it.Agent, 80)
				if it.Human != "" {
					who += " (" + t.inline(it.Human, 80) + ")"
				}
			}
			t.line("%s:%d%s · %s", t.inline(it.Path, 200), it.Line, who, t.inline(it.Text, 220))
		}
		t.close()
	}
	if out.More {
		t.line("Hay más de las que se recogen: acota con «path».")
	}
	if out.Part {
		t.line("No se miraron todos los archivos: repite en un momento o acota con «path».")
	}
	return t.finish(), nil
}
