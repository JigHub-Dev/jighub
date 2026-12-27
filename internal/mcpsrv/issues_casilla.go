package mcpsrv

// task_to_sub_issue: convierte una casilla de la descripción en sub-issue (POST …/issues/{n}/tasks/{casilla}/sub-issue),
// como `jh issue casilla`.

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type taskToSubIssueInput struct {
	Project     string `json:"project" jsonschema:"org/proyecto"`
	Number      int    `json:"number" jsonschema:"el issue que tiene la casilla"`
	Task        int    `json:"task" jsonschema:"qué casilla de la descripción, contando desde 1"`
	TextVersion string `json:"text_version" jsonschema:"la que da get_issue: si el texto ya es otro, no se hace nada"`
}

func registerTaskToSubIssue(srv *mcp.Server, s *session) {
	add(srv, "task_to_sub_issue", "Casilla a sub-issue", "Convierte en sub-issue una casilla de la descripción de un issue: abre el issue nuevo y deja la casilla enlazada. Pide ser su autor o project.land. Cuenta en tus topes de issues.", false, s.taskToSubIssue)
}

func (s *session) taskToSubIssue(ctx context.Context, in taskToSubIssueInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Number < 1 || in.Task < 1 {
		return "", errors.New("«number» es el issue y «task» la casilla, desde 1")
	}
	var out struct {
		Number int    `json:"number"`
		URL    string `json:"url"`
	}
	path := base + "/issues/" + strconv.Itoa(in.Number) + "/tasks/" + strconv.Itoa(in.Task) + "/sub-issue"
	if err := s.call(ctx, http.MethodPost, path, map[string]any{"text_version": in.TextVersion}, &out); err != nil {
		return "", err
	}
	return s.dice("Creado el sub-issue #") + strconv.Itoa(out.Number) + s.dice(" de #") + strconv.Itoa(in.Number) + ". " + out.URL, nil
}
