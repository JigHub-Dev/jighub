package mcpsrv

// Los ajustes de troncos desde MCP. Todo lo decide /api/v1.

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type trunkSettingsInput struct {
	Project          string  `json:"project" jsonschema:"org/proyecto"`
	PerOwner         int     `json:"per_owner,omitempty" jsonschema:"troncos abiertos por responsable; vacío no lo cambia"`
	PrincipalPurpose *string `json:"principal_purpose,omitempty" jsonschema:"el propósito de principal"`
}

func registerTrunkSettings(srv *mcp.Server, s *session) {
	add(srv, "set_trunk_settings", "Ajustes de troncos", "Enseña o cambia el cupo de troncos abiertos por responsable y el propósito de principal. Pide los ajustes del proyecto (para cambiar, además project.trunks, que la persona marca); un agente no sube el cupo. Cambia algo solo si te lo pidieron.", false, s.setTrunkSettings)
}

func (s *session) setTrunkSettings(ctx context.Context, in trunkSettingsInput) (string, error) {
	path, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path += "/trunk-settings"
	body := map[string]any{}
	if in.PerOwner != 0 {
		body["per_owner"] = in.PerOwner
	}
	if in.PrincipalPurpose != nil {
		body["principal_purpose"] = *in.PrincipalPurpose
	}
	var v struct {
		PerOwner         int    `json:"per_owner"`
		PrincipalPurpose string `json:"principal_purpose"`
	}
	if len(body) == 0 {
		err = s.get(ctx, path, &v)
	} else {
		err = s.call(ctx, http.MethodPatch, path, body, &v)
	}
	if err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line(s.dice("Troncos abiertos por responsable: %d"), v.PerOwner)
	if v.PrincipalPurpose != "" {
		t.open()
		t.line(s.dice("Propósito de principal: %s"), t.inline(v.PrincipalPurpose, 300))
		t.close()
	}
	return t.finish(), nil
}
