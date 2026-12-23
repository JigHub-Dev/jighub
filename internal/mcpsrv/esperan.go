package mcpsrv

// awaiting_reply: lo que en un proyecto espera respuesta de quien lo mantiene (GET …/awaiting-reply). Los títulos y los
// nombres son texto ajeno.

import (
	"context"
	"strconv"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var awaitingReasons = map[string]string{"unanswered": "sin responder", "no_accepted_answer": "pregunta sin respuesta aceptada", "first_contribution": "primera contribución",
	"help_offer": "sin decidir", "wiki_suggestion": "sin decidir", "report": "sin resolver", "appeal": "sin resolver", "held": "sin aprobar"}

type awaitingInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Days    int    `json:"days,omitempty" jsonschema:"desde hace más de cuántos días, de 1 a 365; por defecto 7"`
	textInput
}

func registerAwaiting(srv *mcp.Server, s *session) {
	add(srv, "awaiting_reply", "Lo que espera tu respuesta", "Para quien mantiene: discusiones, preguntas, primeras contribuciones y colas (ofrecimientos, wiki; reportes, apelaciones y retenidos solo personas) sin respuesta desde hace más de N días (7).", true, s.awaitingReply)
}

func (s *session) awaitingReply(ctx context.Context, in awaitingInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path := base + "/awaiting-reply"
	if in.Days > 0 {
		path += "?days=" + strconv.Itoa(in.Days)
	}
	var d struct {
		Days int  `json:"days"`
		More bool `json:"more"`
		Data []struct {
			Reason string    `json:"reason"`
			Kind   string    `json:"kind"`
			Number int       `json:"number"`
			Title  string    `json:"title"`
			Author string    `json:"author"`
			Since  time.Time `json:"since"`
			URL    string    `json:"url"`
		} `json:"data"`
	}
	if err := s.get(ctx, path, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("Nada espera respuesta desde hace más de %d días.", d.Days)
		return t.finish(), nil
	}
	for _, x := range d.Data {
		cosa := x.Kind
		if x.Number > 0 {
			cosa += " " + strconv.Itoa(x.Number)
		}
		t.line("%s · %s · desde %s · %s", cosa, awaitingReasons[x.Reason], x.Since.UTC().Format("2006-01-02"), x.URL)
		t.open()
		if x.Author == "" {
			t.line("%s", t.inline(x.Title, 200))
		} else {
			t.line("%s (de %s)", t.inline(x.Title, 200), t.inline(x.Author, 80))
		}
		t.close()
	}
	if d.More {
		t.line("(hay más: sube days para ver solo lo más antiguo)")
	}
	return t.finish(), nil
}
