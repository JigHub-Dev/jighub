package mcpsrv

// list_release_watches: qué versiones y marcadores vigila la persona del token, en todos sus proyectos. Todo lo decide /api/v1.

import (
	"context"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type releaseWatchListInput struct {
	Cursor string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

func registerReleaseWatchList(srv *mcp.Server, s *session) {
	add(srv, "list_release_watches", "Mis avisos de versiones", "De qué proyectos te avisan de versiones nuevas o de marcadores que se mueven. Solo personas.", true, s.listReleaseWatches)
}

func (s *session) listReleaseWatches(ctx context.Context, in releaseWatchListInput) (string, error) {
	q := url.Values{"limit": {"50"}}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	var list page[struct {
		Project  string   `json:"project"`
		Releases bool     `json:"releases"`
		Markers  []string `json:"markers"`
	}]
	if err := s.get(ctx, "/api/v1/user/release-watches?"+q.Encode(), &list); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(list.Data) == 0 {
		t.line("No vigilas versiones ni marcadores de ningún proyecto.")
		return t.finish(), nil
	}
	t.open()
	for _, x := range list.Data {
		var what []string
		if x.Releases {
			what = append(what, "versiones nuevas")
		}
		for _, m := range x.Markers {
			what = append(what, "@"+m)
		}
		t.line("- %s: %s", t.inline(x.Project, 160), t.inline(strings.Join(what, ", "), 600))
	}
	t.close()
	if list.Next != "" {
		t.line("Hay más: cursor %s", list.Next)
	}
	return t.finish(), nil
}
