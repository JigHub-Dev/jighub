package mcpsrv

// cancel_issue_import: para una importación de issues o descarta un archivo subido (DELETE …/issue-source-imports/{id} y
// …/issue-imports/{id}), como `jh issue importacion-cancelar` y `jh issue archivo-descartar`.

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type cancelImportInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      string `json:"id" jsonschema:"el identificador de la importación o del archivo"`
	Archive bool   `json:"archive,omitempty" jsonschema:"true: es un archivo de upload_issue_archive; sin él, una importación de import_issues"`
}

func registerCancelIssueImport(srv *mcp.Server, s *session) {
	add(srv, "cancel_issue_import", "Parar una importación de issues", "Para una importación de issues de import_issues (lo ya importado se queda) o, con archive, descarta un archivo subido con upload_issue_archive (no deshace una importación hecha).", false, s.cancelIssueImport)
}

func (s *session) cancelIssueImport(ctx context.Context, in cancelImportInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	id, err := uuid.Parse(strings.TrimSpace(in.ID))
	if err != nil {
		return "", errors.New("«id» es el identificador que dio import_issues o upload_issue_archive")
	}
	kind, done := "/issue-source-imports/", "Importación parada; lo ya importado se queda."
	if in.Archive {
		kind, done = "/issue-imports/", "Archivo descartado."
	}
	if err := s.call(ctx, http.MethodDelete, base+kind+id.String(), nil, nil); err != nil {
		return "", err
	}
	return done, nil
}
