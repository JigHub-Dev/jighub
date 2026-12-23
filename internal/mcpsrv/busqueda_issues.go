package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"
)

// search_issues: issues y propuestas de todos los proyectos que el TOKEN alcanza. Es GET /api/v1/search/issues; aquí solo se
// pasa a texto corto, con las fechas para ver lo que lleva tiempo esperando. Títulos y nombres son texto ajeno.

const searchIssuesPage = "20"

type searchIssuesInput struct {
	Query  string `json:"query" jsonschema:"texto y filtros: is:issue|propuesta|open|closed|unida|cambios-pedidos|aprobada|sin-revisar|desactualizada|esperando|aceptado, autor:yo, asignado:yo, etiqueta:, org:, proyecto:org/nombre, desde:/hasta:AAAA-MM-DD, actualizado:<AAAA-MM-DD, sin:asignado, orden:antiguos|actualizados; por fecha límite (vencidos), list_issues"`
	Cursor string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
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
		Number    int       `json:"number"`
		Title     string    `json:"title"`
		State     string    `json:"state"`
		CreatedAt time.Time `json:"created_at"`
		UpdatedAt time.Time `json:"updated_at"`
	}
	var d struct {
		Hint string `json:"hint"`
		Next string `json:"next_cursor"`
		Data []struct {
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
				Review string `json:"review"`
				Check  string `json:"check"`
			} `json:"proposal"`
		} `json:"data"`
	}
	if err := s.get(ctx, "/api/v1/search/issues?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Data) == 0 {
		t.line("Sin coincidencias.")
		if d.Hint != "" {
			t.line("%s", t.inline(d.Hint, 400))
		}
	}
	for _, x := range d.Data {
		var it thing
		var kind, author, marks string
		switch {
		case x.Issue != nil:
			it, kind, author = x.Issue.thing, "issue", t.who(x.Issue.Author)
		case x.Proposal != nil:
			it, kind, author = x.Proposal.thing, "propuesta", t.inline(x.Proposal.Author, 80)
			marks = propMarksText(x.Proposal.Review, x.Proposal.Check)
		default:
			continue
		}
		state := enClaro(it.State)
		if x.Proposal != nil {
			state = enClaraF(it.State)
		}
		t.line("\n%s/%s %s %d [%s]%s", x.Org, x.Project, kind, it.Number, state, marks)
		t.open()
		when := ""
		if !it.CreatedAt.IsZero() && !it.UpdatedAt.IsZero() {
			when = " · abierto " + it.CreatedAt.UTC().Format(time.DateOnly) + ", movido " + it.UpdatedAt.UTC().Format(time.DateOnly)
		}
		t.line("%s (de %s)%s", t.inline(it.Title, 200), author, when)
		t.close()
	}
	if d.Next != "" {
		t.line("\nHay más: repite la misma búsqueda con cursor=%q.", d.Next)
	}
	return t.finish(), nil
}
