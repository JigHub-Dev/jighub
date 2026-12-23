package mcpsrv

// Las organizaciones de la instalación: GET /api/v1/instance/organizations. Solo para la persona que la administra.

import (
	"context"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerInstanceOrgs(srv *mcp.Server, s *session) {
	add(srv, "instance_organizations", "Organizaciones de la instalación", "Cada organización de la instalación con sus miembros, proyectos y dueños activos. Solo lectura; solo para la persona que administra la instalación, con un token sin recortar.", true, s.instanceOrgs)
}

type instanceOrgsIn struct {
	Query     string `json:"query,omitempty" jsonschema:"solo las que contienen esto en el nombre"`
	Ownerless bool   `json:"ownerless,omitempty" jsonschema:"solo las que no tienen dueño activo"`
}

func (s *session) instanceOrgs(ctx context.Context, in instanceOrgsIn) (string, error) {
	var out struct {
		Total         int  `json:"total"`
		Truncated     bool `json:"truncated"`
		Organizations []struct {
			Slug     string   `json:"slug"`
			Members  int      `json:"members"`
			Projects int      `json:"projects"`
			Owners   []string `json:"owners"`
		} `json:"organizations"`
	}
	q := url.Values{}
	if in.Query != "" {
		q.Set("q", in.Query)
	}
	if in.Ownerless {
		q.Set("ownerless", "true")
	}
	path := "/api/v1/instance/organizations"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("%d organizaciones", out.Total)
	for _, o := range out.Organizations {
		t.line("%s miembros=%d proyectos=%d dueños=%s", o.Slug, o.Members, o.Projects, strings.Join(o.Owners, ", "))
	}
	if out.Truncated {
		t.line("Hay más: acota con query.")
	}
	return t.finish(), nil
}
