package mcpsrv

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Traer discusiones de un zip.

func registerDiscussionImport(srv *mcp.Server, s *session) {
	add(srv, "import_discussions", "Traer discusiones de un zip", "Trae las discusiones de la carpeta «discusiones» de la exportación de un proyecto; lo que ya está no se toca y no avisa a nadie. Pide project.settings.", false, s.importDiscussions)
}

type importDiscussionsInput struct {
	Project       string `json:"project" jsonschema:"org/proyecto"`
	ContentBase64 string `json:"content_base64" jsonschema:"el zip, en base64"`
	textInput
}

func (s *session) importDiscussions(ctx context.Context, in importDiscussionsInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	data, err := base64.StdEncoding.DecodeString(in.ContentBase64)
	if err != nil {
		return "", errors.New("content_base64 no es base64 válido")
	}
	rec, err := s.send(ctx, "POST", base+"/discussions/import", zipBody(data), 0)
	if err != nil {
		return "", err
	}
	var out struct {
		Created  int `json:"created"`
		Existing int `json:"existing"`
		Comments int `json:"comments"`
		Hidden   int `json:"hidden"`
		Skipped  []struct {
			Title string `json:"title"`
			Why   string `json:"why"`
		} `json:"skipped"`
		More int `json:"more"`
	}
	if err := json.Unmarshal(rec.body.Bytes(), &out); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	t.line(s.dice("Discusiones nuevas: %d. Ya estaban (no se tocaron): %d. Comentarios nuevos: %d."), out.Created, out.Existing, out.Comments)
	if out.Hidden > 0 {
		t.line(s.dice("Comentarios ocultos o borrados en el origen, que no vienen: %d."), out.Hidden)
	}
	if len(out.Skipped) > 0 {
		t.line("%s", s.dice("No entraron:"))
		t.open()
		for _, p := range out.Skipped {
			t.line("- %s: %s", t.inline(p.Title, 200), t.inline(p.Why, 200))
		}
		t.close()
		if out.More > 0 {
			t.line(s.dice("Y %d más."), out.More)
		}
		if out.Created+out.Existing+out.Comments == 0 {
			return "", errors.New(t.finish())
		}
	}
	return t.finish(), nil
}
