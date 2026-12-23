package mcpsrv

import (
	"context"
	"net/http"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type undoIssueDiscussionInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Number  int    `json:"number" jsonschema:"número del issue que se convirtió en discusión"`
}

func registerUndoIssueDiscussion(srv *mcp.Server, s *session) {
	add(srv, "undo_issue_discussion", "Deshacer una conversión en discusión", "Deshace la conversión de issue a discusión. Solo si te lo pidieron, y tu responsable (o tú) mantiene el proyecto.", false, s.undoIssueDiscussion)
}

func (s *session) undoIssueDiscussion(ctx context.Context, in undoIssueDiscussionInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var out struct {
		Discussion int  `json:"discussion"`
		Reopened   bool `json:"reopened"`
	}
	if err := s.call(ctx, http.MethodDelete, base+"/issues/"+strconv.Itoa(in.Number)+"/convert", nil, &out); err != nil {
		return "", err
	}
	msg := "Deshecha la conversión del issue " + strconv.Itoa(in.Number) + " de " + in.Project + ". La discusión " + strconv.Itoa(out.Discussion) + " sigue con sus comentarios."
	if out.Reopened {
		msg += " El issue quedó abierto."
	}
	return msg, nil
}
