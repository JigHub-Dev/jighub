package mcpsrv

import (
	"context"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerIssueBoards(srv *mcp.Server, s *session) {
	add(srv, "list_issue_boards", "Tableros de un issue", "En qué tableros está un issue y con qué valores (estado, iteración, fechas…).", true, s.listIssueBoards)
}

func (s *session) listIssueBoards(ctx context.Context, in issueRef) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var v struct {
		Data []struct {
			Board    int    `json:"board"`
			Title    string `json:"title"`
			Closed   bool   `json:"closed"`
			ItemID   string `json:"item_id"`
			Archived bool   `json:"archived"`
			Fields   []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"fields"`
		} `json:"data"`
	}
	if err := s.get(ctx, base+"/issues/"+strconv.Itoa(in.Number)+"/boards", &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(v.Data) == 0 {
		t.line("No está en ningún tablero que puedas leer.")
		return t.finish(), nil
	}
	t.open()
	for _, b := range v.Data {
		marks := ""
		if b.Closed {
			marks += ", tablero cerrado"
		}
		if b.Archived {
			marks += ", archivado"
		}
		t.line("- Tablero %d: %s (item %s%s)", b.Board, t.inline(b.Title, 120), t.inline(b.ItemID, 40), marks)
		for _, f := range b.Fields {
			t.line("  %s: %s", t.inline(f.Name, 80), t.inline(f.Value, 200))
		}
	}
	t.close()
	return t.finish(), nil
}
