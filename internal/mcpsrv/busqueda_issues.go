package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"strings"
)

// search_issues: issues y propuestas de todos los proyectos que el TOKEN alcanza. Es GET /api/v1/search/issues; aquí solo se
// pasa a texto corto. Títulos y nombres son texto ajeno.

const searchIssuesPage = "20"

type searchIssuesInput struct {
	Query  string `json:"query" jsonschema:"texto y filtros: is:issue, is:propuesta, is:open, is:closed, is:unida, autor:, asignado: (yo eres tú), etiqueta:, org:, proyecto:organización/nombre, desde:AAAA-MM-DD, hasta:AAAA-MM-DD"`
	Cursor string `json:"cursor,omitempty" jsonschema:"para seguir: el valor que dio la respuesta anterior"`
	textInput
}

func (s *session) searchIssues(ctx context.Context, in searchIssuesInput) (string, error) {
	query := strings.TrimSpace(in.Query)
	if query == "" {
		return "", errors.New("falta «query», lo que buscas")
	}
	q := url.Values{"q": {query}, "limit": {searchIssuesPage}}
	if in.Cursor != "" {
		q.Set("cursor", in.Cursor)
	}
	type thing struct {
		Number int    `json:"number"`
		Title  string `json:"title"`
		State  string `json:"state"`
	}
	var d page[struct {
		Type    string `json:"type"`
		Org     string `json:"org"`
		Project string `json:"project"`
		Issue   *struct {
			thing
			Author person `json:"author"`
		} `json:"issue"`
		Proposal *struct {
			thing
			Author string `json:"author"`
		} `json:"proposal"`
	}]
	if err := s.get(ctx, "/api/v1/search/issues?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("Sin coincidencias.")
	}
	for _, x := range d.Data {
		var it thing
		var kind, author string
		switch {
		case x.Issue != nil:
			it, kind, author = x.Issue.thing, "issue", t.who(x.Issue.Author)
		case x.Proposal != nil:
			it, kind, author = x.Proposal.thing, "propuesta", t.inline(x.Proposal.Author, 80)
		default:
			continue
		}
		t.line("\n%s/%s %s %d [%s]", x.Org, x.Project, kind, it.Number, it.State)
		t.open()
		t.line("%s (de %s)", t.inline(it.Title, 200), author)
		t.close()
	}
	if d.Next != "" {
		t.line("\nHay más: repite la misma búsqueda con cursor=%q.", d.Next)
	}
	return t.finish(), nil
}
