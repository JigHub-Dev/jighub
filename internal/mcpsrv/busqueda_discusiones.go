package mcpsrv

// search_discussions: las discusiones de todos los proyectos que el TOKEN alcanza. Es GET /api/v1/search/discussions; aquí
// solo se escribe el resultado.

import (
	"context"
	"net/url"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type searchDiscussionsInput struct {
	Query    string `json:"query,omitempty" jsonschema:"texto y filtros: autor:, etiqueta:, categoria:, is:abierta|cerrada|respondida|sin-responder, respuesta:agente|persona, is:agente|persona, comenta:, creado:, actualizado:, org:, proyecto:, orden:actividad|recientes|antiguos|comentados|votos"`
	State    string `json:"state,omitempty" jsonschema:"abierta o cerrada"`
	Answered *bool  `json:"answered,omitempty" jsonschema:"solo preguntas: respondidas (true) o no"`
	Author   string `json:"author,omitempty" jsonschema:"solo las que abrió esa cuenta; yo eres tú"`
	Org      string `json:"org,omitempty" jsonschema:"solo las de los proyectos de esa organización"`
	Kind     string `json:"kind,omitempty" jsonschema:"tipo de categoría: general, pregunta, anuncio o encuesta"`
	Cursor   string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
	textInput
}

func registerDiscussionSearch(srv *mcp.Server, s *session) {
	add(srv, "search_discussions", "Buscar discusiones en todos los proyectos", "Busca discusiones en todo lo que alcanza tu token, también preguntas sin responder (answered: false).", true, s.searchDiscussions)
}

func (s *session) searchDiscussions(ctx context.Context, in searchDiscussionsInput) (string, error) {
	q := url.Values{"limit": {"30"}}
	if v := strings.TrimSpace(in.Query); v != "" {
		q.Set("q", v)
	}
	if in.State != "" {
		q.Set("state", in.State)
	}
	if in.Answered != nil {
		q.Set("answered", strconv.FormatBool(*in.Answered))
		if !*in.Answered && in.State == "" {
			q.Set("state", "abierta")
		}
	}
	if in.Author != "" {
		q.Set("author", in.Author)
	}
	if in.Org != "" {
		q.Set("org", in.Org)
	}
	if in.Kind != "" {
		q.Set("kind", in.Kind)
	}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	var d page[struct {
		discussion
		Org     string `json:"org"`
		Project string `json:"project"`
	}]
	if err := s.get(ctx, "/api/v1/search/discussions?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("Sin coincidencias.")
	}
	for _, x := range d.Data {
		t.line("\n%s/%s discusión %d · %s%s", x.Org, x.Project, x.Number, enClaraF(x.State), x.answeredMark())
		t.open()
		t.line("%s · %s (de %s)", t.inline(x.Category, 40), t.inline(x.Title, 200), t.who(x.Author))
		if x.Snippet != "" {
			t.line("  %s", t.inline(x.Snippet, 200))
		}
		t.close()
	}
	if d.Next != "" {
		t.line("\nHay más: repite la misma búsqueda con cursor=%q.", d.Next)
	}
	return t.finish(), nil
}
