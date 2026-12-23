package mcpsrv

// El archivo de issues desde MCP. Lo decide /api/v1: el token de un agente con issues.export o issues.import marcado y quien
// responde por él pudiendo hoy.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// zipBody es un cuerpo que send manda tal cual, como application/zip.
type zipBody []byte

type issueExportInput struct {
	Project       string `json:"project" jsonschema:"org/proyecto"`
	WithoutImages bool   `json:"without_images,omitempty" jsonschema:"true: el archivo no lleva imágenes"`
}

type issueFileInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      string `json:"id" jsonschema:"el identificador que dio export_issues o upload_issue_archive"`
}

type issueUploadInput struct {
	Project       string `json:"project" jsonschema:"org/proyecto, sin issues ni propuestas"`
	ContentBase64 string `json:"content_base64" jsonschema:"el zip que exportó jighub, en base64"`
}

func registerIssueArchive(srv *mcp.Server, s *session) {
	add(srv, "export_issues", "Exportar los issues a un archivo", "Pide el zip con los issues de un proyecto. Hazlo solo si te lo pidieron. Pide issues.export, y quien responde por ti tiene que mantener el proyecto.", false, s.exportIssues)
	add(srv, "issue_export_status", "Estado de una exportación de issues", "Cómo va. Lista (ready), se baja con jh issue exportacion-bajar. Pide lo mismo que export_issues.", true, s.issueExportStatus)
	add(srv, "upload_issue_archive", "Subir un archivo de issues", "Sube el zip que exportó jighub. Solo se comprueba: no escribe nada hasta confirm_issue_archive. Pide issues.import.", false, s.uploadIssueArchive)
	add(srv, "issue_archive_status", "Estado de un archivo de issues subido", "Cómo va y qué trae. Con checked se puede confirmar. Pide issues.import.", true, s.issueArchiveStatus)
	add(srv, "confirm_issue_archive", "Importar un archivo de issues", "Importa el archivo ya comprobado. No se puede deshacer: hazlo solo si te lo pidieron. Pide issues.import.", false, s.confirmIssueArchive)
}

// archiveAnswer trae textos del archivo: van entre las marcas de texto ajeno.
func (s *session) archiveAnswer(ctx context.Context, method, path string, in any) (string, error) {
	var out json.RawMessage
	if err := s.call(ctx, method, path, in, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.open()
	t.line("%s", t.path(strings.TrimSpace(string(out))))
	t.close()
	return t.b.String(), nil
}

func (s *session) exportIssues(ctx context.Context, in issueExportInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	q := url.Values{}
	if in.WithoutImages {
		q.Set("images", "false")
	}
	path := base + "/issue-exports"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return s.archiveAnswer(ctx, http.MethodPost, path, nil)
}

func issueFilePath(in issueFileInput, kind string) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	id, err := uuid.Parse(strings.TrimSpace(in.ID))
	if err != nil {
		return "", errors.New("«id» es el identificador que dio export_issues o upload_issue_archive")
	}
	return base + "/" + kind + "/" + id.String(), nil
}

func (s *session) issueExportStatus(ctx context.Context, in issueFileInput) (string, error) {
	path, err := issueFilePath(in, "issue-exports")
	if err != nil {
		return "", err
	}
	return s.archiveAnswer(ctx, http.MethodGet, path, nil)
}

func (s *session) uploadIssueArchive(ctx context.Context, in issueUploadInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	data, err := base64.StdEncoding.DecodeString(in.ContentBase64)
	if err != nil {
		return "", errors.New("content_base64 no es base64 válido")
	}
	return s.archiveAnswer(ctx, http.MethodPost, base+"/issue-imports", zipBody(data))
}

func (s *session) issueArchiveStatus(ctx context.Context, in issueFileInput) (string, error) {
	path, err := issueFilePath(in, "issue-imports")
	if err != nil {
		return "", err
	}
	return s.archiveAnswer(ctx, http.MethodGet, path, nil)
}

func (s *session) confirmIssueArchive(ctx context.Context, in issueFileInput) (string, error) {
	path, err := issueFilePath(in, "issue-imports")
	if err != nil {
		return "", err
	}
	return s.archiveAnswer(ctx, http.MethodPost, path+"/confirm", nil)
}
