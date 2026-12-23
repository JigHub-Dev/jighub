package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type createProjectInput struct {
	Org         string `json:"org" jsonschema:"organización donde se crea"`
	Name        string `json:"name" jsonschema:"nombre del proyecto nuevo"`
	Title       string `json:"title,omitempty" jsonschema:"nombre para mostrar; sin él, el mismo"`
	Description string `json:"description,omitempty"`
	Visibility  string `json:"visibility,omitempty" jsonschema:"private (por omisión) o internal; publicar se hace en la web"`
}

func registerProjectCreate(srv *mcp.Server, s *session) {
	add(srv, "create_project", "Crear un proyecto", "Crea un proyecto vacío y devuelve la orden que le sube el repositorio de una carpeta (jig git upload). El token necesita project.create, sin límite de proyectos. Úsala solo si te lo pidieron.", false, s.createProject)
}

func (s *session) createProject(ctx context.Context, in createProjectInput) (string, error) {
	org := strings.TrimSpace(in.Org)
	// Va dentro de la ruta: un solo tramo.
	if org == "" || org == "." || org == ".." || strings.ContainsAny(org, "/?#%") {
		return "", errors.New("org es el nombre de la organización, sin barras")
	}
	body := map[string]any{"slug": in.Name, "name": in.Title, "description": in.Description, "visibility": in.Visibility}
	var out struct {
		Project struct {
			Org        string `json:"org"`
			Slug       string `json:"slug"`
			Visibility string `json:"visibility"`
			URL        string `json:"url"`
		} `json:"project"`
		UploadCommand string `json:"upload_command"`
		UploadNote    string `json:"upload_note"`
	}
	if err := s.post(ctx, "/api/v1/orgs/"+url.PathEscape(org)+"/projects/empty", body, &out); err != nil {
		return "", err
	}
	t := &text{}
	t.line("Creado %s/%s (%s) %s", out.Project.Org, out.Project.Slug, out.Project.Visibility, out.Project.URL)
	if out.UploadCommand != "" {
		t.line("Para subirle un repositorio, dentro de su carpeta:")
		t.line("%s", out.UploadCommand)
	}
	t.line("%s", out.UploadNote)
	return t.finish(), nil
}
