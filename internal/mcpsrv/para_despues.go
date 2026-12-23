package mcpsrv

// «Para después»: guardar una discusión o una página de la wiki y ver la lista propia.

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func registerSavedLater(srv *mcp.Server, s *session) {
	add(srv, "list_saved_for_later", "Lo guardado para después", "Las discusiones y páginas de la wiki que guardaste para leerlas luego, lo último primero. Solo las tuyas.", true, s.listSavedLater)
	add(srv, "save_for_later", "Guardar para después", "Guarda una discusión o una página de la wiki (di solo una) en tu lista privada, o la quita con remove. No avisa a nadie.", false, s.saveForLater)
}

type saveForLaterInput struct {
	Project    string `json:"project" jsonschema:"org/proyecto"`
	Discussion int    `json:"discussion,omitempty" jsonschema:"número de la discusión"`
	Page       string `json:"page,omitempty" jsonschema:"dirección de la página de la wiki (la da wiki_search)"`
	Remove     bool   `json:"remove,omitempty" jsonschema:"true: quitarla de la lista"`
}

func (s *session) saveForLater(ctx context.Context, in saveForLaterInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if (in.Discussion > 0) == (in.Page != "") {
		return "", errors.New("di discussion o page, solo una")
	}
	path := base + "/discussions/" + strconv.Itoa(in.Discussion)
	if in.Page != "" {
		wiki, err := wikiBase(in.Project)
		if err != nil {
			return "", err
		}
		if path, err = wikiPagePath(wiki, in.Page); err != nil {
			return "", err
		}
	}
	method, done := http.MethodPut, "Guardada para después."
	if in.Remove {
		method, done = http.MethodDelete, "Quitada de tu lista."
	}
	if err := s.call(ctx, method, path+"/save-for-later", nil, nil); err != nil {
		return "", err
	}
	return done, nil
}

func (s *session) listSavedLater(ctx context.Context, in textInput) (string, error) {
	var out struct {
		Data []struct {
			Project string `json:"project"`
			Kind    string `json:"kind"`
			Number  int    `json:"number"`
			Page    string `json:"page"`
			Title   string `json:"title"`
		} `json:"data"`
	}
	if err := s.get(ctx, "/api/v1/user/saved-for-later", &out); err != nil {
		return "", err
	}
	t := newText(ctx, in)
	if len(out.Data) == 0 {
		t.line("No tienes nada guardado para después.")
		return t.finish(), nil
	}
	t.open()
	for _, x := range out.Data {
		what := "discusión " + strconv.Itoa(x.Number)
		if x.Kind == "wiki" {
			what = "wiki " + t.inline(x.Page, 80)
		}
		t.line("- %s · %s · %s", t.inline(x.Project, 80), what, t.inline(x.Title, 120))
	}
	t.close()
	return t.finish(), nil
}
