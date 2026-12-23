package mcpsrv

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type issueHistoryInput struct {
	issueRef
	Cursor string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
}

func registerIssueHistory(srv *mcp.Server, s *session) {
	add(srv, "issue_history", "Historia de un issue", "Qué se le hizo a un issue, quién y cuándo (estado, título, etiquetas, asignados, hito, relaciones…), de lo más viejo a lo más nuevo. Los comentarios van en get_issue.", true, s.issueHistory)
}

func (s *session) issueHistory(ctx context.Context, in issueHistoryInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{"limit": {"100"}}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	var v struct {
		Data []struct {
			Event string `json:"event"`
			Actor struct {
				Handle string `json:"handle"`
				Kind   string `json:"kind"`
			} `json:"actor"`
			At   time.Time      `json:"at"`
			Data map[string]any `json:"data"`
		} `json:"data"`
		NextCursor *string `json:"next_cursor"`
	}
	if err := s.get(ctx, base+"/issues/"+strconv.Itoa(in.Number)+"/history?"+q.Encode(), &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(v.Data) == 0 {
		t.line("#%d no tiene historia todavía.", in.Number)
		return t.finish(), nil
	}
	// Quién, los títulos y las etiquetas los escribieron otros: todo va entre las marcas de texto ajeno.
	t.open()
	for _, e := range v.Data {
		var data []string
		for _, k := range slices.Sorted(maps.Keys(e.Data)) {
			data = append(data, k+"="+fmt.Sprint(e.Data[k]))
		}
		who := e.Actor.Handle
		if e.Actor.Kind == "agent" {
			who += " (agente)"
		}
		t.line("- %s · %s · %s %s", e.At.UTC().Format("2006-01-02 15:04"), t.inline(who, 80), t.inline(e.Event, 40), t.inline(strings.Join(data, ", "), 500))
	}
	t.close()
	if v.NextCursor != nil {
		t.line("Hay más: cursor %s", t.inline(*v.NextCursor, 200))
	}
	return t.finish(), nil
}
