package mcpsrv

// El diseño propio del perfil o de la página de una organización desde MCP. Todo lo decide /api/v1.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type designInput struct {
	Org    string `json:"org,omitempty" jsonschema:"la organización; vacío es tu perfil"`
	Action string `json:"action,omitempty" jsonschema:"import, publish, unpublish o undo; vacío solo dice cómo está"`
}

func registerDesign(srv *mcp.Server, s *session) {
	add(srv, "manage_design", "Traer y publicar el diseño propio", "Diseño de tu perfil o de la página de una organización (perfil.html y perfil.css del proyecto «perfil»): import al borrador y publish. Publica solo si te lo pidieron. Pide user.profile, u org.profile y ser dueño.", false, s.manageDesign)
}

func (s *session) manageDesign(ctx context.Context, in designInput) (string, error) {
	path := "/api/v1/user/design"
	if in.Org != "" {
		if in.Org == "." || in.Org == ".." || strings.ContainsAny(in.Org, "/?#%") {
			return "", errors.New("«org» es el nombre corto de la organización")
		}
		path = "/api/v1/orgs/" + url.PathEscape(in.Org) + "/design"
	}
	var v struct {
		Draft     bool     `json:"draft"`
		Published bool     `json:"published"`
		Withdrawn bool     `json:"withdrawn"`
		Warnings  []string `json:"warnings"`
	}
	var err error
	if in.Action == "" {
		err = s.get(ctx, path, &v)
	} else {
		err = s.call(ctx, http.MethodPost, path, map[string]any{"action": in.Action}, &v)
	}
	if err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	switch {
	case v.Withdrawn:
		t.line("La instalación retiró este diseño: no se ve.")
	case v.Published:
		t.line("Se ve el diseño propio.")
	default:
		t.line("Se ve el diseño normal.")
	}
	if v.Draft {
		t.line("Hay un borrador guardado.")
	}
	if len(v.Warnings) > 0 {
		t.open()
		for _, w := range v.Warnings {
			t.line("Aviso: %s", t.inline(w, 200))
		}
		t.close()
	}
	return t.finish(), nil
}
