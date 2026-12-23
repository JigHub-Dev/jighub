package mcpsrv

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/authz"
	"jighub/internal/enclaro"
)

type createProjectInput struct {
	Org         string `json:"org" jsonschema:"organización donde se crea"`
	Name        string `json:"name" jsonschema:"nombre del proyecto nuevo"`
	Title       string `json:"title,omitempty" jsonschema:"nombre para mostrar; sin él, el mismo"`
	Description string `json:"description,omitempty"`
	Visibility  string `json:"visibility,omitempty" jsonschema:"private (por omisión), internal o public (pide project.visibility)"`
	Language    string `json:"language,omitempty" jsonschema:"go, rust, node o python: nace con código mínimo, README, .gitignore y jig.toml; sin él, vacío"`
	Readme      bool   `json:"readme,omitempty" jsonschema:"true: nace con un README"`
	License     string `json:"license,omitempty" jsonschema:"mit, apache-2.0, bsd-3-clause o isc"`
	idemInput
}

func registerProjectCreate(srv *mcp.Server, s *session) {
	addCreate(srv, "create_project", "Crear un proyecto", "Crea un proyecto. Sin language, readme ni license nace vacío y da la orden para subirle tu proyecto de jig (jig push). Úsala solo si te lo pidieron. Pide project.create.", s.createProject)
	registerProjectFromTemplate(srv, s) // proyecto_desde_plantilla.go
}

// rolDicho es el nombre que ve quien lee de un rol del servidor.
func rolDicho(code string) string {
	if r := authz.Role(code); r.Rank() > 0 {
		return r.Label()
	}
	return code
}

// ownRole dice el rol con el que quedó quien creó el proyecto.
func (t *text) ownRole(role string) {
	if role == "" {
		return
	}
	t.line("Tu rol en él: %s. Lo que pida más, y qué falta para ello, con what_can_i_do.", rolDicho(role))
}

// nextSetup dice cómo dejar listo un proyecto recién creado; can son los permisos de quien lo creó en él.
func (t *text) nextSetup(can []string) {
	t.line("Para dejarlo listo: community_health dice qué le falta.")
	if !slices.Contains(can, "project.settings") {
		t.line("Con este acceso no cambias sus ajustes (descripción, temas, propiedades): los cambia quien lo mantiene o un token con project.settings (what_can_i_do).")
		return
	}
	t.line("Para ponerle las etiquetas, secciones, referencias y propiedades de otro proyecto de la organización: copy_settings.")
}

func (s *session) createProject(ctx context.Context, in createProjectInput) (string, error) {
	org := strings.TrimSpace(in.Org)
	// Va dentro de la ruta: un solo tramo.
	if org == "" || org == "." || org == ".." || strings.ContainsAny(org, "/?#%") {
		return "", errors.New("org es el nombre de la organización, sin barras")
	}
	body := map[string]any{"slug": in.Name, "name": in.Title, "description": in.Description, "visibility": in.Visibility}
	if in.Language != "" {
		body["language"] = in.Language
	}
	if in.Readme {
		body["readme"] = true
	}
	if in.License != "" {
		body["license"] = in.License
	}
	var out struct {
		Project struct {
			Org        string   `json:"org"`
			Slug       string   `json:"slug"`
			Visibility string   `json:"visibility"`
			URL        string   `json:"url"`
			Can        []string `json:"can"`
			Role       string   `json:"role"`
		} `json:"project"`
		UploadCommand string `json:"upload_command"`
		UploadNote    string `json:"upload_note"`
	}
	if err := s.post(ctx, "/api/v1/orgs/"+url.PathEscape(org)+"/projects/empty", body, &out); err != nil {
		return "", err
	}
	t := &text{}
	t.line("Creado %s/%s (%s) %s", out.Project.Org, out.Project.Slug, enclaro.Visibilidad(out.Project.Visibility), out.Project.URL)
	if out.UploadCommand != "" {
		t.line("Para subirle tu proyecto de jig:")
		t.line("%s", out.UploadCommand)
	}
	t.line("%s", out.UploadNote)
	if out.UploadCommand != "" {
		// Por aquí no viaja historia: quien trae un proyecto de otra forja se entera de cómo llega cada cosa.
		t.line("O con «jh subir . --dueno %s --nombre %s», en la máquina que tiene el código: antes mira nombres, tamaños y archivos de claves. "+
			"Si viene de otra forja: issues con import_issues; etiquetas, hitos, versiones y pull requests cerrados con migrate_project (lo pide una persona). "+
			"Ninguna credencial del otro sitio va en una herramienta.", out.Project.Org, out.Project.Slug)
	}
	t.ownRole(out.Project.Role)
	t.nextSetup(out.Project.Can)
	return t.finish(), nil
}
