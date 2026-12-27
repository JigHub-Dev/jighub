package mcpsrv

// Pedir revisión de un cambio @N, ver las que esperan y retirar una: …/review-requests de la API, con sus permisos. Nombres y
// notas son texto ajeno.

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type reviewRequestsInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Change  uint64 `json:"change" jsonschema:"N del cambio @N"`
	textInput
	restInput // corte.go
}

type requestReviewInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Change   uint64 `json:"change" jsonschema:"N del cambio @N"`
	Reviewer string `json:"reviewer" jsonschema:"persona o agente del proyecto, u organización/equipo"`
	One      bool   `json:"one,omitempty" jsonschema:"con un equipo: a una sola persona, la menos cargada"`
	Note     string `json:"note,omitempty" jsonschema:"qué mirar, hasta 500 caracteres"`
	idemInput
}

type withdrawRequestInput struct {
	Project   string `json:"project" jsonschema:"org/proyecto"`
	RequestID string `json:"request_id" jsonschema:"la solicitud, como la enseña list_review_requests"`
}

func registerReviewRequests(srv *mcp.Server, s *session) {
	add(srv, "list_review_requests", "Revisiones pedidas", "A quién se le pidió revisar un cambio @N y todavía no lo hizo, con el id de cada solicitud.", true, s.listReviewRequests)
	addCreate(srv, "request_review", "Pedir revisión", "Pide revisión de un @N entrado a una persona, agente o equipo (no a su autor). Pide project.land.", s.requestReview)
	add(srv, "withdraw_review_request", "Retirar una revisión pedida", "Retira una solicitud de revisión de un cambio. Un agente solo las que pidió él o le pidieron a él. Pide project.land.", false, s.withdrawReviewRequest)
}

func changeRequestsPath(project string, change uint64) (string, error) {
	base, err := projectPath(project)
	if err != nil {
		return "", err
	}
	if change == 0 {
		return "", errors.New("falta «change»")
	}
	return base + "/changes/" + strconv.FormatUint(change, 10) + "/review-requests", nil
}

func (s *session) listReviewRequests(ctx context.Context, in reviewRequestsInput) (string, error) {
	path, err := changeRequestsPath(in.Project, in.Change)
	if err != nil {
		return "", err
	}
	var d struct {
		Requests []struct {
			ID          string `json:"id"`
			Reviewer    string `json:"reviewer"`
			RequestedBy string `json:"requested_by"`
			Note        string `json:"note"`
		} `json:"review_requests"`
	}
	if err := s.get(ctx, path, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if len(d.Requests) == 0 {
		t.line("Nadie tiene una revisión pedida en @%d.", in.Change)
	}
	for _, r := range d.Requests {
		t.line("Solicitud %s:", r.ID)
		t.open()
		t.line("a @%s, pedida por @%s", t.inline(r.Reviewer, 80), t.inline(r.RequestedBy, 80))
		t.markdown(r.Note, 500)
		t.close()
	}
	return t.finish(), nil
}

func (s *session) requestReview(ctx context.Context, in requestReviewInput) (string, error) {
	path, err := changeRequestsPath(in.Project, in.Change)
	if err != nil {
		return "", err
	}
	body := map[string]any{"reviewer": in.Reviewer, "note": in.Note}
	if in.One {
		body["one"] = true
	}
	var out struct {
		Requests []struct {
			ID       string `json:"id"`
			Reviewer string `json:"reviewer"`
		} `json:"review_requests"`
	}
	if err := s.post(ctx, path, body, &out); err != nil {
		return "", err
	}
	said := "Revisión de @" + strconv.FormatUint(in.Change, 10) + " pedida."
	for _, r := range out.Requests {
		if strings.EqualFold(r.Reviewer, strings.TrimPrefix(strings.TrimSpace(in.Reviewer), "@")) {
			return said + s.deshacer("withdraw_review_request con request_id="+oneLine(r.ID, 40)), nil
		}
	}
	return said + s.deshacer("withdraw_review_request (los request_id, con list_review_requests)"), nil
}

func (s *session) withdrawReviewRequest(ctx context.Context, in withdrawRequestInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	id, err := uuid.Parse(in.RequestID)
	if err != nil {
		return "", errors.New("«request_id» no es el identificador de una solicitud")
	}
	return s.dice("Solicitud retirada."), s.call(ctx, http.MethodDelete, base+"/review-requests/"+id.String(), nil, nil)
}
