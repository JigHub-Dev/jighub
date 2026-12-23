package mcpsrv

// La red de derivados de un proyecto, desde MCP. Todo lo decide /api/v1.

import (
	"context"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type listForksInput struct {
	Project string `json:"project" jsonschema:"el original, org/proyecto"`
	textInput
	restInput // corte.go
}

func registerForkList(srv *mcp.Server, s *session) {
	add(srv, "list_forks", "Derivados de un proyecto", "Los derivados de un proyecto que puedes ver y cuántos cambios le faltan a cada uno para estar al día. No cambia nada.", true, s.listForks)
}

func (s *session) listForks(ctx context.Context, in listForksInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var v struct {
		Origin    string `json:"origin"`
		Total     int    `json:"total"`
		UpToDate  int    `json:"up_to_date"`
		Truncated bool   `json:"truncated"`
		Data      []struct {
			Project     string `json:"project"`
			Description string `json:"description"`
			Behind      *int   `json:"behind"`
		} `json:"data"`
	}
	if err := s.get(ctx, base+"/forks", &v); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if v.Origin != "" {
		t.line("Este proyecto es un derivado de %s.", t.inline(v.Origin, 200))
	}
	if v.Total == 0 {
		t.line("No hay derivados que puedas ver.")
		return t.finish(), nil
	}
	t.line("Derivados: %d, al día %d.", v.Total, v.UpToDate)
	t.open()
	for _, f := range v.Data {
		state := ""
		switch {
		case f.Behind == nil:
		case *f.Behind == 0:
			state = " · al día"
		default:
			state = " · le faltan " + strconv.Itoa(*f.Behind) + " cambio(s)"
		}
		t.line("- %s%s %s", t.inline(f.Project, 200), state, t.inline(f.Description, 120))
	}
	t.close()
	if v.Truncated {
		t.line("Hay más: salen los %d más nuevos (el tope).", len(v.Data))
	}
	return t.finish(), nil
}
