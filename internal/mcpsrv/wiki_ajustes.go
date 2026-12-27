package mcpsrv

// Quién edita la wiki desde MCP. Todo lo decide /api/v1.

import (
	"context"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type wikiEditorsInput struct {
	Project         string `json:"project" jsonschema:"org/proyecto"`
	MaintainersOnly bool   `json:"maintainers_only" jsonschema:"true deja la wiki solo para quien mantiene"`
}

func registerWikiSettings(srv *mcp.Server, s *session) {
	add(srv, "set_wiki_editors", "Cambiar quién edita la wiki", "Deja la wiki solo para quien mantiene, o la abre a quien contribuye. Pide los ajustes del proyecto; un agente solo puede cerrarla. Solo si te lo pidieron.", false, s.setWikiEditors)
}

func (s *session) setWikiEditors(ctx context.Context, in wikiEditorsInput) (string, error) {
	path, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if err := s.call(ctx, http.MethodPut, path+"/wiki/settings", map[string]any{"maintainers_only": in.MaintainersOnly}, nil); err != nil {
		return "", err
	}
	t := &text{}
	if in.MaintainersOnly {
		t.line("%s", s.dice("La wiki la edita solo quien mantiene."))
	} else {
		t.line("%s", s.dice("La wiki la edita quien pueda contribuir."))
	}
	return t.finish(), nil
}
