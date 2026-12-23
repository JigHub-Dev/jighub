package mcpsrv

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerWikiPin(srv *mcp.Server, s *session) {
	add(srv, "wiki_pin", "Fijar una página de la wiki", "Fija una página al principio del índice de la wiki, o la suelta con unpin. Caben 10. Pide project.settings y quien responde por él tiene que mantener el proyecto.", false, s.wikiPin)
}

type wikiPinInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Page    string `json:"page" jsonschema:"dirección de la página (la da wiki_search)"`
	Unpin   bool   `json:"unpin,omitempty" jsonschema:"true: soltarla"`
}

func (s *session) wikiPin(ctx context.Context, in wikiPinInput) (string, error) {
	base, err := wikiBase(in.Project)
	if err != nil {
		return "", err
	}
	path, err := wikiPagePath(base, in.Page)
	if err != nil {
		return "", err
	}
	method, done := "PUT", "Fijada al principio del índice."
	if in.Unpin {
		method, done = "DELETE", "Suelta: vuelve a su sitio en el índice."
	}
	if err := s.call(ctx, method, path+"/pin", nil, nil); err != nil {
		return "", err
	}
	return done, nil
}
