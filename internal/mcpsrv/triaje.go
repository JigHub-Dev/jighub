package mcpsrv

// triage_queue: la cola de triaje de un proyecto. Son tres búsquedas de la lista de issues (GET …/issues?q=); aquí solo se
// juntan y se pasan a texto corto. Títulos y nombres son texto ajeno.

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type triageInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Queue   string `json:"queue,omitempty" jsonschema:"solo esa cola: sin-responder, del-autor, sin-etiquetas, sin-responsable o sin-hito; obligatoria con cursor"`
	Include string `json:"include,omitempty" jsonschema:"además de las tres de siempre: sin-responsable, sin-hito o las dos separadas por coma"`
	cursorInput
	textInput
}

var triageQueues = []struct{ key, title, q string }{
	{"sin-responder", "Sin responder", "is:open sin:respuesta orden:antiguos"},
	{"del-autor", "Quien lo abrió volvió a escribir", "is:open respuesta:del-autor orden:antiguos"},
	{"sin-etiquetas", "Sin etiquetas", "is:open no:etiqueta orden:antiguos"},
}

// triageExtraQueues solo salen si se piden, con include o por su nombre en queue (como `jh triaje --incluir`).
var triageExtraQueues = []struct{ key, title, q string }{
	{"sin-responsable", "Sin responsable", "is:open sin:responsable orden:antiguos"},
	{"sin-hito", "Sin hito", "is:open sin:hito orden:antiguos"},
}

func registerTriage(srv *mcp.Server, s *session) {
	add(srv, "triage_queue", "Cola de triaje", "Lo que hay por atender en los issues abiertos: sin responder, con respuesta del autor y sin etiquetas (include añade sin responsable o sin hito). Luego get_issue o update_issue.", true, s.triageQueue)
}

func (s *session) triageQueue(ctx context.Context, in triageInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Cursor != "" && in.Queue == "" {
		return "", errors.New("con cursor di queue, la cola que lo dio")
	}
	queues := slices.Clone(triageQueues)
	wanted := []string{in.Queue}
	for _, x := range strings.Split(in.Include, ",") {
		if x = strings.TrimSpace(x); x == "" {
			continue
		}
		if x != "sin-responsable" && x != "sin-hito" {
			return "", errors.New("«include» admite sin-responsable y sin-hito, separados por comas")
		}
		wanted = append(wanted, x)
	}
	for _, c := range triageExtraQueues {
		if slices.Contains(wanted, c.key) {
			queues = append(queues, c)
		}
	}
	t := newText(ctx, in.textInput)
	found := false
	for _, c := range queues {
		if in.Queue != "" && c.key != in.Queue {
			continue
		}
		found = true
		var d page[struct {
			Number int    `json:"number"`
			Title  string `json:"title"`
			Author person `json:"author"`
		}]
		if err := s.get(ctx, withCursor(base+"/issues?"+url.Values{"q": {c.q}, "limit": {"10"}}.Encode(), in.Cursor), &d); err != nil {
			return "", err
		}
		t.line("\n%s:", c.title)
		if len(d.Data) == 0 {
			t.line("Nada.")
		}
		for _, x := range d.Data {
			t.line("#%d", x.Number)
			t.open()
			t.line("%s (de %s)", t.inline(x.Title, 200), t.who(x.Author))
			t.close()
		}
		if d.Next != "" {
			t.line("(hay más: repite con queue=%q cursor=%q)", c.key, d.Next)
		}
	}
	if !found {
		return "", errors.New("«queue» es sin-responder, del-autor, sin-etiquetas, sin-responsable o sin-hito")
	}
	return t.finish(), nil
}
