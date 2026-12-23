package mcpsrv

// Importar issues desde MCP: un repositorio público o un CSV. Todo lo decide /api/v1 (project.settings). Sin token del origen.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type issueImportInput struct {
	Project  string `json:"project" jsonschema:"org/proyecto"`
	Source   string `json:"source" jsonschema:"github, gitlab, gitea o csv"`
	Repo     string `json:"repo,omitempty" jsonschema:"repositorio público: dueño/repo o grupo/proyecto"`
	Server   string `json:"server,omitempty" jsonschema:"servidor propio de GitLab, Gitea o Forgejo"`
	OpenOnly bool   `json:"open_only,omitempty" jsonschema:"true: sin los cerrados del origen"`
	CSV      string `json:"csv,omitempty" jsonschema:"el texto del archivo CSV, con sus encabezados"`
	CSVName  string `json:"csv_name,omitempty" jsonschema:"nombre del archivo, para la nota de procedencia"`
	// Columns: campo (title, body, status...) y encabezado; en labels, closed, assignees, estimate, due, comments, parent,
	// blocked_by y blocks, una lista.
	Columns   map[string]any    `json:"columns,omitempty" jsonschema:"solo CSV: encabezado de title, body, status, milestone, date, author, id, type, labels, closed, assignees, estimate, due, comments, parent, blocked_by o blocks; lo que falte se elige solo"`
	Assignees map[string]string `json:"assignees,omitempty" jsonschema:"solo CSV: nombre como viene en el archivo y handle del miembro"`
	Preview   bool              `json:"preview,omitempty" jsonschema:"solo CSV: true enseña qué pasaría sin escribir nada"`
	idemInput
}

type issueImportStatusInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	ID      string `json:"id,omitempty" jsonschema:"el de import_issues; sin él, la más reciente"`
}

func registerIssueImport(srv *mcp.Server, s *session) {
	addCreate(srv, "import_issues", "Importar issues", "Trae issues de un repositorio público o de un CSV (mira antes preview: lo importado no se vuelve a tocar), en segundo plano (get_issue_import). Hazlo solo si te lo pidieron. Pide project.settings.", s.importIssues)
	add(srv, "get_issue_import", "Estado de una importación de issues", "Cómo va o cómo terminó una importación: cuántos entraron, errores y lo que quedó fuera. Pide project.settings.", true, s.getIssueImport)
}

// importAnswer es lo que contestó la API. Trae textos del origen y del archivo: van entre las marcas de texto ajeno.
func (s *session) importAnswer(ctx context.Context, method, path string, in any) (string, error) {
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

func (s *session) importIssues(ctx context.Context, in issueImportInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	body := map[string]any{"source": in.Source, "repo": in.Repo, "server": in.Server, "open_only": in.OpenOnly}
	if in.CSV != "" {
		name := in.CSVName
		if name == "" {
			name = "issues.csv"
		}
		body["file"] = map[string]any{"name": name, "content": []byte(in.CSV)}
	}
	if in.Columns != nil {
		body["columns"] = in.Columns
	}
	if in.Assignees != nil {
		body["assignees"] = in.Assignees
	}
	path := base + "/issue-source-imports"
	if in.Preview {
		path += "/preview"
	}
	return s.importAnswer(ctx, http.MethodPost, path, body)
}

func (s *session) getIssueImport(ctx context.Context, in issueImportStatusInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	id := in.ID
	if id == "" {
		id = "latest"
	}
	return s.importAnswer(ctx, http.MethodGet, base+"/issue-source-imports/"+url.PathEscape(id), nil)
}
