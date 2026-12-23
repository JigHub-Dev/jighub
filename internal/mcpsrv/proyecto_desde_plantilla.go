package mcpsrv

// Crear un proyecto desde una plantilla por MCP: listarlas y crear. Lo deciden las rutas de /api/v1 (org.project.create, y leer la
// plantilla; si no es pública, poder escribir en ella).

import (
	"context"
	"errors"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/enclaro"
)

type projectTemplatesInput struct {
	Org    string `json:"org" jsonschema:"organización donde se quiere crear"`
	Cursor string `json:"cursor,omitempty" jsonschema:"para seguir la lista"`
}

type fromTemplateInput struct {
	Org         string `json:"org" jsonschema:"organización donde se crea"`
	Template    string `json:"template" jsonschema:"org/proyecto de la plantilla, como lo da list_project_templates"`
	Name        string `json:"name" jsonschema:"nombre del proyecto nuevo"`
	Title       string `json:"title,omitempty" jsonschema:"nombre para mostrar; sin él, el mismo"`
	Description string `json:"description,omitempty"`
	Visibility  string `json:"visibility,omitempty" jsonschema:"private, internal o public, nunca más visible que la plantilla; public pide además project.visibility"`
	idemInput
}

func registerProjectFromTemplate(srv *mcp.Server, s *session) {
	add(srv, "list_project_templates", "Plantillas de proyecto", "Las plantillas desde las que puedes crear un proyecto en una organización. Pide project.create.", true, s.listProjectTemplates)
	addCreate(srv, "create_project_from_template", "Crear un proyecto desde una plantilla", "Crea un proyecto copiando los archivos, las etiquetas y los ajustes de una plantilla, sin su historia, issues ni miembros. Pide project.create. Úsala solo si te lo pidieron.", s.createProjectFromTemplate)
}

// orgBase es la ruta de la API de una organización: su nombre va dentro, así que es un solo tramo.
func orgBase(raw string) (string, error) {
	org := strings.TrimSpace(raw)
	if org == "" || org == "." || org == ".." || strings.ContainsAny(org, "/?#%") {
		return "", errors.New("org es el nombre de la organización, sin barras")
	}
	return "/api/v1/orgs/" + url.PathEscape(org), nil
}

func (s *session) listProjectTemplates(ctx context.Context, in projectTemplatesInput) (string, error) {
	base, err := orgBase(in.Org)
	if err != nil {
		return "", err
	}
	path := base + "/templates"
	if in.Cursor != "" {
		path += "?cursor=" + url.QueryEscape(in.Cursor)
	}
	var pg struct {
		Data []struct {
			Template    string `json:"template"`
			Name        string `json:"name"`
			Description string `json:"description"`
			Visibility  string `json:"visibility"`
		} `json:"data"`
		NextCursor string `json:"next_cursor"`
	}
	if err := s.get(ctx, path, &pg); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if len(pg.Data) == 0 {
		t.line("No hay plantillas que puedas usar aquí. create_project crea un proyecto vacío.")
		return t.finish(), nil
	}
	// Nombres y descripciones los escribió quien cuida cada plantilla, que puede ser otra organización.
	t.open()
	for _, x := range pg.Data {
		t.line("%s (%s): %s %s", t.inline(x.Template, 120), enclaro.Visibilidad(x.Visibility), t.inline(x.Name, 120), t.inline(x.Description, 200))
	}
	t.close()
	if pg.NextCursor != "" {
		t.line("Hay más: cursor=%s", pg.NextCursor)
	}
	return t.finish(), nil
}

func (s *session) createProjectFromTemplate(ctx context.Context, in fromTemplateInput) (string, error) {
	base, err := orgBase(in.Org)
	if err != nil {
		return "", err
	}
	body := map[string]any{"template": strings.TrimSpace(in.Template), "slug": in.Name, "name": in.Title, "description": in.Description, "visibility": in.Visibility}
	var out struct {
		Project struct {
			Org        string   `json:"org"`
			Slug       string   `json:"slug"`
			Visibility string   `json:"visibility"`
			URL        string   `json:"url"`
			Can        []string `json:"can"`
			Role       string   `json:"role"`
		} `json:"project"`
		SkippedFiles []string `json:"skipped_files"`
		NotCopied    []string `json:"not_copied"`
	}
	if err := s.post(ctx, base+"/projects/from-template", body, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("Creado %s/%s (%s) %s", out.Project.Org, out.Project.Slug, enclaro.Visibilidad(out.Project.Visibility), out.Project.URL)
	if len(out.SkippedFiles) > 0 {
		// Las rutas salen de la plantilla, que escribió otra persona.
		t.line("No se copiaron porque suelen llevar secretos:")
		t.open()
		for _, p := range out.SkippedFiles {
			t.line("%s", t.inline(p, 200))
		}
		t.close()
	}
	for _, why := range out.NotCopied {
		t.line("%s", why)
	}
	t.ownRole(out.Project.Role)
	t.nextSetup(out.Project.Can)
	return t.finish(), nil
}
