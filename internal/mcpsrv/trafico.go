package mcpsrv

// project_traffic: las visitas a las páginas web de un proyecto (GET …/traffic), como `jh trafico`. Las rutas y los
// dominios son texto ajeno.

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type trafficInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	textInput
}

func registerTraffic(srv *mcp.Server, s *session) {
	add(srv, "project_traffic", "Tráfico de un proyecto", "Visitas web del proyecto en 14 días. Pide project.settings.", true, s.projectTraffic)
}

func (s *session) projectTraffic(ctx context.Context, in trafficInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var d struct {
		Views int64 `json:"views"`
		Days  []struct {
			Day      string `json:"day"`
			Views    int64  `json:"views"`
			Visitors int64  `json:"visitors"`
		} `json:"days"`
		Pages []struct {
			Path  string `json:"path"`
			Views int64  `json:"views"`
		} `json:"pages"`
		Referrers []struct {
			Domain string `json:"domain"`
			Views  int64  `json:"views"`
		} `json:"referrers"`
	}
	if err := s.get(ctx, base+"/traffic", &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("Vistas en 14 días: %d", d.Views)
	for _, x := range d.Days {
		if x.Views > 0 {
			t.line("- %s: %d vistas, %d visitantes", x.Day, x.Views, x.Visitors)
		}
	}
	t.open()
	for _, x := range d.Pages {
		t.line("Página %s: %d", t.inline(x.Path, 200), x.Views)
	}
	for _, x := range d.Referrers {
		t.line("Desde %s: %d", t.inline(x.Domain, 120), x.Views)
	}
	t.close()
	return t.finish(), nil
}
