package mcpsrv

// La escala de estimación de un proyecto en MCP. La estimación de cada issue va en open_issue y update_issue.

import (
	"context"
	"errors"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type estimateScaleInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Scale   string `json:"scale" jsonschema:"points (0 a 999), sizes (XS a XXL) o off para apagarlas"`
}

func registerEstimates(srv *mcp.Server, s *session) {
	add(srv, "set_issue_estimates", "Estimaciones de un proyecto", "Enciende, cambia o apaga las estimaciones de los issues de un proyecto; no borra ninguna. Pide project.settings.", false, s.setEstimateScale)
}

func (s *session) setEstimateScale(ctx context.Context, in estimateScaleInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	scale := in.Scale
	switch scale {
	case "points", "sizes":
	case "off":
		scale = ""
	default:
		return "", errors.New("«scale» es points, sizes u off")
	}
	if err := s.call(ctx, http.MethodPut, base+"/issues/estimates", map[string]any{"scale": scale}, nil); err != nil {
		return "", err
	}
	if scale == "" {
		return s.dice("Apagadas las estimaciones de ") + in.Project + s.dice(". Las puestas se conservan."), nil
	}
	return s.dice("Estimaciones de ") + in.Project + ": " + scale + ".", nil
}
