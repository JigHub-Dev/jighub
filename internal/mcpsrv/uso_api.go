package mcpsrv

// Uso de la API: GET /api/v1/user/usage (docs/diseno/uso-de-la-api.md). Solo lo de la cuenta de quien pregunta.

import (
	"context"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerAPIUsage(srv *mcp.Server, s *session) {
	add(srv, "api_usage", "Tu uso de la API", "Uso y rechazos por límite de tus tokens y aplicaciones. Pide un token sin recortar.", true, s.apiUsage)
}

type apiUsageIn struct {
	Days int `json:"days,omitempty" jsonschema:"de 1 a 30"`
	textInput
}

func (s *session) apiUsage(ctx context.Context, in apiUsageIn) (string, error) {
	path := "/api/v1/user/usage"
	if in.Days != 0 {
		path += "?days=" + strconv.Itoa(in.Days)
	}
	var out struct {
		Days  int    `json:"days"`
		Since string `json:"since"`
		Data  []struct {
			Kind        string `json:"kind"`
			Name        string `json:"name"`
			Ended       bool   `json:"ended"`
			Requests    int64  `json:"requests"`
			Errors      int64  `json:"errors"`
			RateLimited int64  `json:"rate_limited"`
			Routes      []struct {
				Route       string `json:"route"`
				Requests    int64  `json:"requests"`
				Errors      int64  `json:"errors"`
				RateLimited int64  `json:"rate_limited"`
			} `json:"routes"`
		} `json:"data"`
	}
	if err := s.get(ctx, path, &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line("Uso de la API en los últimos %d días (desde %s).", out.Days, out.Since)
	if len(out.Data) == 0 {
		t.line("No hay peticiones contadas.")
	}
	for _, x := range out.Data {
		ended := ""
		if x.Ended {
			ended = " (terminado)"
		}
		t.line("%s %s%s: %d peticiones, %d errores, %d rechazadas por límite", x.Kind, x.Name, ended, x.Requests, x.Errors, x.RateLimited)
		for _, r := range x.Routes {
			t.line("  %s: %d, %d errores, %d rechazadas", r.Route, r.Requests, r.Errors, r.RateLimited)
		}
	}
	return t.finish(), nil
}
