package mcpsrv

// Enlazar a mano un cambio con un issue, o quitar el enlace, y ver desde dónde se cita algo. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type linkIssueInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Change  uint64 `json:"change" jsonschema:"número del cambio @N"`
	Issue   int    `json:"issue" jsonschema:"número de issue del mismo proyecto"`
	Rel     string `json:"rel,omitempty" jsonschema:"relates (por defecto), fixes o follows: lo que el cambio hace con el issue"`
	Remove  bool   `json:"remove,omitempty" jsonschema:"true: quita el enlace puesto a mano"`
}

type manualLinks struct {
	Links []struct {
		ID       int64  `json:"id"`
		Incoming bool   `json:"incoming"`
		Ref      string `json:"ref"`
	} `json:"links"`
}

func registerLinks(srv *mcp.Server, s *session) {
	add(srv, "link_issue", "Enlazar un cambio con un issue", "Enlaza a mano un cambio @N con un issue, o quita con remove ese enlace. No cierra el issue. Pide project.land.", false, s.linkIssue)
	add(srv, "list_citations", "Ver desde dónde se cita algo", "Desde dónde se cita un cambio, un issue o una propuesta (quién escribió @N, #N u org/proyecto#N apuntando ahí). Solo lo que puedes leer.", true, s.listCitations)
}

func (s *session) linkIssue(ctx context.Context, in linkIssueInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Change == 0 || in.Issue <= 0 {
		return "", errors.New("di el cambio (change) y el issue")
	}
	change, issue := "@"+strconv.FormatUint(in.Change, 10), "#"+strconv.Itoa(in.Issue)
	fromChange := base + "/changes/" + strconv.FormatUint(in.Change, 10) + "/links"
	if !in.Remove {
		if err := s.post(ctx, fromChange, map[string]any{"target": issue, "rel": in.Rel}, nil); err != nil {
			return "", err
		}
		return fmt.Sprintf(s.dice("Enlazado %s con el issue %s."), change, issue), nil
	}
	var got manualLinks
	if err := s.get(ctx, fromChange, &got); err != nil {
		return "", err
	}
	// El enlace pudo ponerse desde el cambio o desde el issue: se quita desde el lado que lo tiene.
	n := 0
	for _, l := range got.Links {
		if l.Ref != issue {
			continue
		}
		path := fromChange
		if l.Incoming {
			path = base + "/issues/" + strconv.Itoa(in.Issue) + "/links"
		}
		if err := s.call(ctx, http.MethodDelete, path+"/"+strconv.FormatInt(l.ID, 10), nil, nil); err != nil {
			return "", err
		}
		n++
	}
	if n == 0 {
		return fmt.Sprintf(s.dice("No había un enlace a mano entre %s y %s."), change, issue), nil
	}
	return fmt.Sprintf(s.dice("Quitado el enlace entre %s y %s."), change, issue), nil
}

type citationsInput struct {
	textInput
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Change   uint64 `json:"change,omitempty" jsonschema:"número del cambio @N"`
	Issue    int    `json:"issue,omitempty" jsonschema:"número de issue"`
	Proposal int    `json:"proposal,omitempty" jsonschema:"número de propuesta"`
}

func (s *session) listCitations(ctx context.Context, in citationsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var what, path string
	switch {
	case in.Change != 0 && in.Issue == 0 && in.Proposal == 0:
		what, path = "@"+strconv.FormatUint(in.Change, 10), "/changes/"+strconv.FormatUint(in.Change, 10)
	case in.Change == 0 && in.Issue > 0 && in.Proposal == 0:
		what, path = "#"+strconv.Itoa(in.Issue), "/issues/"+strconv.Itoa(in.Issue)
	case in.Change == 0 && in.Issue == 0 && in.Proposal > 0:
		what, path = "#"+strconv.Itoa(in.Proposal), "/proposals/"+strconv.Itoa(in.Proposal)
	default:
		return "", errors.New("di uno: change, issue o proposal")
	}
	var got struct {
		CitedBy []struct {
			Ref   string `json:"ref"`
			Kind  string `json:"kind"`
			Title string `json:"title"`
			URL   string `json:"url"`
		} `json:"cited_by"`
	}
	if err := s.get(ctx, base+path+"/cited-by", &got); err != nil {
		return "", err
	}
	if len(got.CitedBy) == 0 {
		return "Nada que puedas leer cita " + what + ".", nil
	}
	t := newText(ctx, in.textInput)
	t.line("Citan %s:", what)
	t.open()
	for _, c := range got.CitedBy {
		t.line("- %s (%s) %s %s", c.Ref, c.Kind, t.inline(c.Title, 200), c.URL)
	}
	t.close()
	return t.finish(), nil
}
