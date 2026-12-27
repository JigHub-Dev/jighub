package mcpsrv

// Los sitios web de todos los proyectos: /api/v1/instance/sites. Solo para la persona que administra la instalación. Por aquí
// se listan y se apagan; permitir de nuevo uno apagado lo hace una persona (web, jh o API).

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerInstanceSiteTools(srv *mcp.Server, s *session) {
	add(srv, "instance_sites", "Sitios web de la instalación", "Los sitios web de todos los proyectos y cuáles apagó la administración. Solo el administrador de la instalación, con token sin recortar e instance.manage.", true, s.instanceSites)
	add(srv, "disable_instance_site", "Apagar el sitio de un proyecto", "Apaga el sitio web de un proyecto (abuso) sin vuelta por aquí; el motivo lo lee quien lo mantiene. Solo si te lo pidieron. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.disableInstanceSite)
}

type instanceSitesIn struct {
	Page int `json:"page,omitempty" jsonschema:"página, desde 1"`
}

type disableInstanceSiteIn struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Reason  string `json:"reason" jsonschema:"por qué se apaga, hasta 500 caracteres"`
}

func (s *session) instanceSites(ctx context.Context, in instanceSitesIn) (string, error) {
	var out struct {
		Sites []struct {
			Project       string `json:"project"`
			URL           string `json:"url"`
			Enabled       bool   `json:"enabled"`
			BlockedAt     string `json:"blocked_at"`
			BlockedReason string `json:"blocked_reason"`
		} `json:"sites"`
		More bool `json:"more"`
	}
	path := "/api/v1/instance/sites"
	if in.Page > 1 {
		path += "?page=" + strconv.Itoa(in.Page)
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if len(out.Sites) == 0 {
		t.line("No hay sitios.")
	}
	for _, x := range out.Sites {
		t.line("%s %s publicado=%v apagado_por_la_administración=%q %s", x.Project, x.URL, x.Enabled, x.BlockedAt, x.BlockedReason)
	}
	if out.More {
		t.line("Hay más: pide la página siguiente.")
	}
	return t.finish(), nil
}

func (s *session) disableInstanceSite(ctx context.Context, in disableInstanceSiteIn) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.Reason) == "" {
		return "", errors.New("di en «reason» por qué se apaga")
	}
	path := "/api/v1/instance/sites/" + strings.TrimPrefix(base, "/api/v1/projects/") + "/block"
	if err := s.call(ctx, http.MethodPost, path, map[string]string{"reason": in.Reason}, nil); err != nil {
		return "", err
	}
	return s.dice("Sitio de ") + strings.TrimSpace(in.Project) + s.dice(" apagado."), nil
}
