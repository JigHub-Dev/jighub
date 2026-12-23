package mcpsrv

// A quién pedirle la revisión: GET …/proposals/{n}/suggested-reviewers, con sus permisos.

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type suggestedReviewersInput struct {
	textInput
	Project string `json:"project" jsonschema:"org/proyecto"`
	Number  int    `json:"number" jsonschema:"número de la propuesta"`
}

func registerSuggestedReviewers(srv *mcp.Server, s *session) {
	add(srv, "suggest_reviewers", "A quién pedirle la revisión", "Los responsables que CODEOWNERS da a lo que toca una propuesta y hasta 3 cuentas más que escribieron las líneas que cambia, con el porqué. Solo sugiere; para pedirla usa request_review o update_proposal. Pide project.land, o ser quien la propuso.", true, s.suggestReviewers)
}

func (s *session) suggestReviewers(ctx context.Context, in suggestedReviewersInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Number < 1 {
		return "", errors.New("falta el número de la propuesta")
	}
	var d struct {
		Suggested []struct {
			User   string   `json:"user"`
			Paths  []string `json:"paths"`
			Status string   `json:"status"`
		} `json:"suggested"`
		Codeowners bool   `json:"has_codeowners"`
		Unread     string `json:"unread_reason"`
		Unowned    int    `json:"unowned_paths"`
		Partial    bool   `json:"partial"`
		Authors    []struct {
			User   string `json:"user"`
			Reason string `json:"reason"`
		} `json:"by_authorship"`
		AuthorPartial bool `json:"authorship_partial"`
	}
	if err := s.get(ctx, base+"/proposals/"+strconv.Itoa(in.Number)+"/suggested-reviewers", &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	switch {
	case !d.Codeowners:
		t.line("El proyecto no tiene CODEOWNERS.")
	case d.Unread != "":
		t.line("CODEOWNERS no se pudo leer entero.")
	default:
		t.line("Responsables sugeridos: %d. Rutas sin responsable: %d.", len(d.Suggested), d.Unowned)
		if len(d.Suggested) > 0 {
			t.open()
			for _, o := range d.Suggested {
				t.line("- %s %s: %s", t.inline(o.User, 120), t.inline(enClaro(o.Status), 20), t.inline(strings.Join(o.Paths, ", "), 400))
			}
			t.close()
		}
		if d.Partial {
			t.line("Puede haber más responsables: la propuesta pasa de los topes y las sugerencias salen de una parte.")
		}
	}
	t.line("Por autoría: %d.", len(d.Authors))
	if len(d.Authors) > 0 {
		t.open()
		for _, a := range d.Authors {
			t.line("- %s: %s", t.inline(a.User, 120), t.inline(a.Reason, 400))
		}
		t.close()
	}
	if d.AuthorPartial {
		t.line("La autoría sale de una parte de los archivos.")
	}
	return t.finish(), nil
}
