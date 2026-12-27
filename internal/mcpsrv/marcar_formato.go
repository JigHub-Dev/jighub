package mcpsrv

// Apuntar un @N como cambio de solo formato o quitarlo. Todo lo decide /api/v1 (internal/api/autoria_formato_marcar.go).

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type formatOnlyInput struct {
	Project string `json:"project" jsonschema:"org/proyecto"`
	Change  uint64 `json:"change" jsonschema:"N del cambio @N"`
	Remove  bool   `json:"remove,omitempty" jsonschema:"quitarlo de la lista en vez de apuntarlo"`
}

func registerFormatOnly(srv *mcp.Server, s *session) {
	add(srv, "mark_format_only", "Marcar un cambio como de solo formato", "Apunta un @N de solo formato en .jighub/autoria-ignorar (o lo quita). Es un cambio al tronco; sin permiso queda como propuesta.", false, s.markFormatOnly)
}

func (s *session) markFormatOnly(ctx context.Context, in formatOnlyInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	if in.Change == 0 {
		return "", errors.New("falta «change»")
	}
	method, done := http.MethodPut, "apuntado como solo formato"
	if in.Remove {
		method, done = http.MethodDelete, "quitado de la lista de solo formato"
	}
	var out struct {
		Tx       uint64 `json:"tx"`
		Proposal int    `json:"proposal"`
		Pending  bool   `json:"pending_approval"`
		Approval string `json:"approval"`
	}
	if err := s.call(ctx, method, fmt.Sprintf("%s/changes/%d/format-only", base, in.Change), nil, &out); err != nil {
		return "", err
	}
	switch {
	case out.Proposal > 0:
		return fmt.Sprintf(s.dice("No entró al tronco: quedó como propuesta %s#%d."), in.Project, out.Proposal), nil
	case out.Pending:
		return fmt.Sprintf(s.dice("No entró todavía: espera la aprobación %s."), oneLine(out.Approval, 40)), nil
	}
	return fmt.Sprintf(s.dice("@%d %s (entró en %s @%d)."), in.Change, done, in.Project, out.Tx), nil
}
