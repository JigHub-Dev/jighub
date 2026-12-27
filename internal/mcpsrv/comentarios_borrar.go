package mcpsrv

// delete_comment: borrar un comentario propio. Es DELETE …/comments/{id}: que sea de quien llama lo decide la API. Con etag va
// como If-Match (sin_pisar.go) y no se borra un texto que ya es otro.

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type deleteCommentInput struct {
	Project    string `json:"project" jsonschema:"org/proyecto"`
	CommentID  string `json:"comment_id" jsonschema:"el comentario, como lo enseñan get_issue, get_review y get_discussion"`
	Issue      int    `json:"issue,omitempty" jsonschema:"número del issue"`
	Proposal   int    `json:"proposal,omitempty" jsonschema:"número de la propuesta"`
	Change     uint64 `json:"change,omitempty" jsonschema:"N del cambio @N"`
	Discussion int    `json:"discussion,omitempty" jsonschema:"número de la discusión"`
	ETag       string `json:"etag,omitempty" jsonschema:"el que dio edit_comment al leerlo: si el texto ya es otro, no se borra"`
}

func registerCommentDelete(srv *mcp.Server, s *session) {
	registerDeletedComments(srv, s) // comentarios_papelera.go
	add(srv, "delete_comment", "Borrar un comentario tuyo", "Borra un comentario tuyo (di solo un sitio): queda marcado y en el historial; no se deshace.", false, s.deleteComment)
}

func (s *session) deleteComment(ctx context.Context, in deleteCommentInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var paths []string
	if in.Issue > 0 {
		paths = append(paths, "/issues/"+strconv.Itoa(in.Issue))
	}
	if in.Proposal > 0 {
		paths = append(paths, "/proposals/"+strconv.Itoa(in.Proposal))
	}
	if in.Change > 0 {
		paths = append(paths, "/changes/"+strconv.FormatUint(in.Change, 10))
	}
	if in.Discussion > 0 {
		paths = append(paths, "/discussions/"+strconv.Itoa(in.Discussion))
	}
	if len(paths) != 1 {
		return "", errors.New("di exactamente uno: issue, proposal, change o discussion")
	}
	id, err := uuid.Parse(in.CommentID)
	if err != nil {
		return "", errors.New("«comment_id» no es el identificador de un comentario")
	}
	err = s.call(ifMatch(ctx, in.ETag), http.MethodDelete, base+paths[0]+"/comments/"+id.String(), nil, nil)
	if err != nil {
		return "", staleError(err, "edit_comment sin body")
	}
	return s.dice("Comentario borrado."), nil
}
