package mcpsrv

// El informe de uso de la instalación: GET /api/v1/instance/usage. Solo para la persona que la administra.

import (
	"context"
	"net/url"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// instanceUsageRows es cuántas organizaciones se enseñan; el informe entero sale en CSV o JSON.
const instanceUsageRows = 100

func registerInstanceUsage(srv *mcp.Server, s *session) {
	add(srv, "instance_usage", "Uso de la instalación", "Personas activas, inactivas y desactivadas de la instalación y los miembros, proyectos y espacio de cada organización. Solo para la persona que la administra, con un token sin recortar.", true, s.instanceUsage)
}

type instanceUsageIn struct {
	InactiveDays int `json:"inactive_days,omitempty" jsonschema:"días sin actividad para contar como inactiva; 90 si no se dice"`
}

func (s *session) instanceUsage(ctx context.Context, in instanceUsageIn) (string, error) {
	path := "/api/v1/instance/usage"
	if in.InactiveDays > 0 {
		path += "?" + url.Values{"inactive_days": {strconv.Itoa(in.InactiveDays)}}.Encode()
	}
	var out struct {
		InactiveDays int `json:"inactive_days"`
		People       struct {
			Total     int `json:"total"`
			Active    int `json:"active"`
			Inactive  int `json:"inactive"`
			Disabled  int `json:"disabled"`
			NeverSeen int `json:"never_seen"`
		} `json:"people"`
		Agents struct {
			Total int `json:"total"`
		} `json:"agents"`
		Organizations []struct {
			Slug     string `json:"slug"`
			Members  int64  `json:"members"`
			Projects int64  `json:"projects"`
			Total    int64  `json:"total_bytes"`
		} `json:"organizations"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	p := out.People
	t.line("Personas: %d (activas %d, sin actividad en %d días %d, desactivadas %d, sin haber entrado %d). Agentes: %d.",
		p.Total, p.Active, out.InactiveDays, p.Inactive, p.Disabled, p.NeverSeen, out.Agents.Total)
	for i, o := range out.Organizations {
		if i == instanceUsageRows {
			t.line("… y %d organizaciones más; el informe entero sale con «jh instalacion uso --csv organizaciones».", len(out.Organizations)-i)
			break
		}
		t.line("%s: %d miembros, %d proyectos, %d bytes", o.Slug, o.Members, o.Projects, o.Total)
	}
	return t.finish(), nil
}
