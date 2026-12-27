package mcpsrv

// Quitarse de una revisión pedida que no toca: DELETE …/review-queue, con sus permisos.

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type declineReviewInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Proposal int    `json:"proposal,omitempty" jsonschema:"número de la propuesta"`
	Change   uint64 `json:"change,omitempty" jsonschema:"N del cambio @N, si no es una propuesta"`
}

func registerDeclineReview(srv *mcp.Server, s *session) {
	add(srv, "decline_review", "Quitarme de una revisión", "Quita a la cuenta del token de una revisión que le pidieron y no le toca, de una propuesta o de un cambio @N. Solo su propia petición. Pide project.comment.", false, s.declineReview)
}

func (s *session) declineReview(ctx context.Context, in declineReviewInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	query := ""
	switch {
	case in.Proposal > 0 && in.Change == 0:
		query = "?proposal=" + strconv.Itoa(in.Proposal)
	case in.Change > 0 && in.Proposal == 0:
		query = "?change=" + strconv.FormatUint(in.Change, 10)
	default:
		return "", errors.New("manda «proposal» o «change», uno de los dos")
	}
	return s.dice("Ya no se te pide esa revisión."), s.call(ctx, http.MethodDelete, base+"/review-queue"+query, nil, nil)
}
