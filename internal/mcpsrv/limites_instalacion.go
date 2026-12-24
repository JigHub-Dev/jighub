package mcpsrv

// Límites de peticiones de la instalación: /api/v1/instance/limits. Solo para la persona que la administra.

import (
	"context"
	"net/http"
	"net/url"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerInstanceLimits(srv *mcp.Server, s *session) {
	add(srv, "instance_limits", "Límites de la instalación", "Límites de peticiones por minuto de la instalación. Solo el administrador de la instalación, con token sin recortar e instance.manage.", true, s.instanceLimits)
	add(srv, "set_instance_limit", "Cambiar un límite de la instalación", "Límite de peticiones de TODA la instalación; uno bajo deja fuera a la gente. Solo si te lo pidieron. Solo el administrador de la instalación, con token sin recortar e instance.manage.", false, s.setInstanceLimit)
}

type instanceLimitsIn struct{}

type setInstanceLimitIn struct {
	Limit     string `json:"limit" jsonschema:"web, token, account, anonymous, org_agents, org o mcp"`
	PerMinute *int   `json:"per_minute,omitempty" jsonschema:"peticiones por minuto; 0 es sin tope donde se admite; sin él vuelve a la configuración"`
}

type instanceLimitsOut struct {
	Limits []struct {
		Key         string `json:"key"`
		Description string `json:"description"`
		PerMinute   int    `json:"per_minute"`
		Configured  int    `json:"configured"`
		Override    *int   `json:"override"`
	} `json:"limits"`
}

func (s *session) instanceLimits(ctx context.Context, _ instanceLimitsIn) (string, error) {
	var out instanceLimitsOut
	if err := s.get(ctx, "/api/v1/instance/limits", &out); err != nil {
		return "", err
	}
	return limitsText(ctx, out), nil
}

func (s *session) setInstanceLimit(ctx context.Context, in setInstanceLimitIn) (string, error) {
	var out instanceLimitsOut
	path := "/api/v1/instance/limits/" + url.PathEscape(in.Limit)
	var err error
	if in.PerMinute != nil {
		err = s.call(ctx, http.MethodPut, path, map[string]int{"per_minute": *in.PerMinute}, &out)
	} else {
		err = s.call(ctx, http.MethodDelete, path, nil, &out)
	}
	if err != nil {
		return "", err
	}
	return limitsText(ctx, out), nil
}

func limitsText(ctx context.Context, x instanceLimitsOut) string {
	t := newText(ctx, textInput{})
	t.line("Peticiones por minuto (0: sin tope):")
	for _, l := range x.Limits {
		changed := ""
		if l.Override != nil {
			changed = " (puesto por la administración)"
		}
		t.line("%s: %d, configurado %d%s. %s", l.Key, l.PerMinute, l.Configured, changed, l.Description)
	}
	return t.finish()
}
