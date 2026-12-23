package mcpsrv

// La página de una organización: qué hace, sus proyectos, su gente y sus agentes. Todo lo decide /api/v1. Cambiarla
// (org_editar.go) es de sus dueños.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"jighub/internal/enclaro"
)

type orgPageInput struct {
	Org   string `json:"org" jsonschema:"organización (nombre corto)"`
	Query string `json:"query,omitempty" jsonschema:"solo los proyectos con este texto en el nombre, la descripción o los temas"`
	cursorInput
	textFromInput
	textInput
}

func registerOrgPage(srv *mcp.Server, s *session) {
	add(srv, "org_page", "La página de una organización", "Qué hace una organización (descripción, enlaces, presentación y proyectos fijados), sus proyectos, su gente y sus agentes. Solo lo que puedes ver.", true, s.orgPage)
	add(srv, "set_org_listing", "Salir o no en la página de tu organización", "Pone o quita tu cuenta de la lista de la página de una organización de la que eres miembro; sigues siendo miembro. Necesita el permiso user.profile.", false, s.setOrgListing)
}

func (s *session) orgPage(ctx context.Context, in orgPageInput) (string, error) {
	org := strings.TrimSpace(in.Org)
	if org == "" || org == "." || org == ".." || strings.ContainsAny(org, "/?#%") {
		return "", errors.New("«org» es el nombre corto de la organización")
	}
	var page struct {
		Name          string   `json:"name"`
		Description   string   `json:"description"`
		URL           string   `json:"url"`
		Website       string   `json:"website"`
		Location      string   `json:"location"`
		ContactEmail  string   `json:"contact_email"`
		Verified      string   `json:"verified_domain"`
		Readme        string   `json:"readme"`
		MemberReadme  string   `json:"member_readme"`
		ReadmeProject string   `json:"readme_project"`
		Languages     []string `json:"languages"`
		Links         []struct {
			Label string `json:"label"`
			URL   string `json:"url"`
		} `json:"links"`
		HelpWanted []struct {
			Project string `json:"project"`
			Tasks   int    `json:"tasks"`
		} `json:"help_wanted"`
		Pins     []string `json:"pins"`
		Releases []struct {
			Project string `json:"project"`
			Tag     string `json:"tag"`
			Title   string `json:"title"`
		} `json:"releases"`
		People []struct {
			Handle string `json:"handle"`
			Name   string `json:"display_name"`
			Kind   string `json:"kind"`
			Role   string `json:"role"`
		} `json:"people"`
	}
	base := "/api/v1/orgs/" + url.PathEscape(org)
	if in.Cursor != "" { // solo lo que sigue de la lista de proyectos
		projects, err := s.orgProjectList(ctx, base, in)
		if err != nil {
			return "", err
		}
		t := newText(ctx, in.textInput)
		t.open()
		t.orgProjects(org, projects.Data)
		t.close()
		projects.more(t)
		return t.finish(), nil
	}
	etag, err := s.getTagged(ctx, base+"/profile", &page)
	if err != nil {
		return "", err
	}
	if in.TextFrom != "" {
		return newText(ctx, in.textInput).restOf(in.TextFrom, false, map[string]string{"readme": page.Readme, "member_readme": page.MemberReadme})
	}
	projects, err := s.orgProjectList(ctx, base, in)
	if err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("Organización %s · %s", org, page.URL)
	if etag != "" {
		t.line("etag: %s (mándalo en edit_org_page para no pisar el cambio de otro)", etag)
	}
	if page.ReadmeProject != "" {
		t.line("Su presentación es el README.md de %s.", page.ReadmeProject)
	}
	t.open()
	t.line("%s", t.inline(page.Name, 120))
	if page.Description != "" {
		t.line("%s", t.inline(page.Description, 280))
	}
	if len(page.Languages) > 0 {
		t.line("Lenguajes: %s", t.inline(strings.Join(page.Languages, ", "), 200))
	}
	if page.Website != "" {
		t.line("Sitio: %s", t.inline(page.Website, 300))
	}
	if page.Verified != "" {
		t.line("Dominio verificado: %s", t.inline(page.Verified, 253))
	}
	if page.Location != "" {
		t.line("Lugar: %s", t.inline(page.Location, 100))
	}
	if page.ContactEmail != "" {
		t.line("Correo de contacto: %s", t.inline(page.ContactEmail, 254))
	}
	for _, l := range page.Links {
		t.line("Enlace %s: %s", t.inline(l.Label, 40), t.inline(l.URL, 300))
	}
	if page.Readme != "" {
		t.longMarkdown(page.Readme, 0, 4000, "readme")
	}
	if page.MemberReadme != "" {
		t.line("Solo para miembros:")
		t.longMarkdown(page.MemberReadme, 0, 4000, "member_readme")
	}
	if len(page.Pins) > 0 {
		t.line("Fijados: %s", t.inline(strings.Join(page.Pins, ", "), 800))
	}
	for _, h := range page.HelpWanted {
		t.line("Busca ayuda: %s (tareas libres: %d; míralas con find_starter_issues)", t.inline(h.Project, 200), h.Tasks)
	}
	for _, r := range page.Releases {
		t.line("Versión: %s %s · %s", t.inline(r.Project, 200), t.inline(r.Tag, 64), t.inline(r.Title, 200))
	}
	t.orgProjects(org, projects.Data)
	t.line("Gente y agentes (%d):", len(page.People))
	for _, p := range page.People {
		t.line("- @%s · %s · %s %s", t.inline(p.Handle, 80), t.inline(p.Name, 80), t.inline(p.Kind, 10), t.inline(enclaro.Rol(p.Role), 40))
	}
	t.close()
	projects.more(t)
	return t.finish(), nil
}

type orgListingInput struct {
	Org    string `json:"org" jsonschema:"organización (nombre corto)"`
	Listed bool   `json:"listed" jsonschema:"true: sales en la página; false: dejas de salir"`
}

func (s *session) setOrgListing(ctx context.Context, in orgListingInput) (string, error) {
	org := strings.TrimSpace(in.Org)
	if org == "" || org == "." || org == ".." || strings.ContainsAny(org, "/?#%") {
		return "", errors.New("«org» es el nombre corto de la organización")
	}
	if err := s.call(ctx, http.MethodPut, "/api/v1/orgs/"+url.PathEscape(org)+"/membership", map[string]any{"listed": in.Listed}, nil); err != nil {
		return "", err
	}
	if in.Listed {
		return "Sales en la página de " + org + ".", nil
	}
	return "Ya no sales en la página de " + org + ".", nil
}

type orgProjectRow struct {
	Slug        string `json:"slug"`
	Description string `json:"description"`
	Visibility  string `json:"visibility"`
}

func (s *session) orgProjectList(ctx context.Context, base string, in orgPageInput) (page[orgProjectRow], error) {
	var projects page[orgProjectRow]
	q := url.Values{"limit": {"100"}}
	if find := strings.TrimSpace(in.Query); find != "" {
		q.Set("q", find)
	}
	err := s.get(ctx, withCursor(base+"/projects?"+q.Encode(), in.Cursor), &projects)
	return projects, err
}

func (t *text) orgProjects(org string, list []orgProjectRow) {
	t.line("Proyectos (%d):", len(list))
	for _, p := range list {
		t.line("- %s/%s · %s · %s", org, t.inline(p.Slug, 100), t.inline(enclaro.Visibilidad(p.Visibility), 30), t.inline(p.Description, 160))
	}
}
