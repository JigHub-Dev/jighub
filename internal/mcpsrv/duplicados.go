package mcpsrv

// Posibles duplicados antes de abrir un issue o una discusión (GET …/possible-duplicates).

import (
	"context"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type duplicatesInput struct {
	Project    string `json:"project" jsonschema:"org/proyecto"`
	Title      string `json:"title" jsonschema:"el título que ibas a usar"`
	Discussion bool   `json:"discussion,omitempty" jsonschema:"true: entre las discusiones; sin él, entre los issues"`
	textInput
}

func registerDuplicates(srv *mcp.Server, s *session) {
	add(srv, "find_duplicates", "Buscar duplicados", "Antes de open_issue u open_discussion: los que ya hay, abiertos o cerrados, con un título parecido. Si uno es lo mismo, comenta ahí en vez de abrir otro.", true, s.findDuplicates)
}

func (s *session) findDuplicates(ctx context.Context, in duplicatesInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{"title": {clip(in.Title, 200)}}
	if in.Discussion {
		q.Set("kind", "discussion")
	}
	var d struct {
		Data []struct {
			Number int    `json:"number"`
			Title  string `json:"title"`
			Open   bool   `json:"open"`
		} `json:"data"`
	}
	if err := s.get(ctx, base+"/possible-duplicates?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("No hay ninguno con un título parecido.")
		return t.finish(), nil
	}
	t.line("Parecidos (el más parecido primero):")
	t.open()
	for _, c := range d.Data {
		state := "abierto"
		if !c.Open {
			state = "cerrado"
		}
		t.line("- #%d (%s) %s", c.Number, state, t.inline(c.Title, 200))
	}
	t.close()
	if in.Discussion {
		t.line("Léelas con get_discussion (las ya contestadas, con search_discussions answered=true). Para cerrar la repetida (tuya o si moderas): set_discussion con state=cerrada, state_reason=duplicate y duplicate_of.")
	} else {
		t.line("Léelos con get_issue. Para cerrar el repetido (tuyo o si mantienes): update_issue con state=closed, state_reason=duplicate y duplicate_of; si no puedes, dilo con comment.")
	}
	return t.finish(), nil
}
