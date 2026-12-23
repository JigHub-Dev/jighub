package mcpsrv

// Exportar el proyecto entero desde MCP. Lo decide /api/v1: pide authz.ProjectExport marcado en el token.

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type exportInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	idemInput
}

type exportListInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	cursorInput
}

type exportRow struct {
	ID    string   `json:"id"`
	State string   `json:"state"`
	Error string   `json:"error"`
	Notes []string `json:"notes"`
	Bytes int64    `json:"bytes"`
	URL   string   `json:"url"` // solo al pedirla
}

func registerProjectExport(srv *mcp.Server, s *session) {
	addCreate(srv, "export_project", "Exportar el proyecto entero", "Pide el archivo con el proyecto entero, sin la historia del código. Pide project.export, y ella tiene que ser dueña. Úsala solo si te lo pidieron.", s.exportProject)
	add(srv, "project_exports", "Exportaciones del proyecto", "Tus exportaciones del proyecto y en qué estado están. Mismo permiso que export_project. El archivo se baja con jh.", true, s.projectExports)
}

func (s *session) exportProject(ctx context.Context, in exportInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var x exportRow
	if err := s.post(ctx, base+"/exports", nil, &x); err != nil {
		return "", err
	}
	said := "Exportación pedida: " + x.ID + ". Mira con project_exports cuándo está lista y bájala con jh proyecto exportacion-bajar. " +
		"El zip no lleva la historia del código ni los paquetes: su LEEME.md dice cómo llevarlos."
	if x.URL != "" {
		said += "\n" + oneLine(x.URL, 300)
	}
	return said, nil
}

func (s *session) projectExports(ctx context.Context, in exportListInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var pg page[exportRow]
	if err := s.get(ctx, withCursor(base+"/exports", in.Cursor), &pg); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	if len(pg.Data) == 0 {
		t.line("No has pedido ninguna exportación de este proyecto.")
	}
	for _, x := range pg.Data {
		t.line("%s: %s, %d bytes %s", x.ID, enClaraF(x.State), x.Bytes, t.inline(x.Error, 300))
		for _, n := range x.Notes { // nombran adjuntos y versiones que puso otra persona
			t.open()
			t.line("  %s", t.inline(n, 500))
			t.close()
		}
	}
	pg.more(t)
	return t.finish(), nil
}
