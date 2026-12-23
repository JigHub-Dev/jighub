package mcpsrv

// check_config: qué de la configuración del proyecto no va a funcionar. Es GET …/config-check, con sus permisos.

import (
	"context"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type checkConfigInput struct {
	textInput
	Project string `json:"project" jsonschema:"org/proyecto"`
	Ref     uint64 `json:"ref,omitempty" jsonschema:"N del cambio @N; sin él, la punta"`
}

func registerCheckConfig(srv *mcp.Server, s *session) {
	add(srv, "check_config", "Revisar la configuración", "Lo que de .jighub/, .editorconfig, CODEOWNERS y jig.toml no va a funcionar. Úsala tras tocarlos.", true, s.checkConfig)
}

func (s *session) checkConfig(ctx context.Context, in checkConfigInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	path := base + "/config-check"
	if in.Ref > 0 {
		path += "?ref=" + strconv.FormatUint(in.Ref, 10)
	}
	var d struct {
		Tx       uint64   `json:"tx"`
		Checked  []string `json:"checked"`
		Problems []struct {
			Path    string `json:"path"`
			Line    int    `json:"line"`
			Message string `json:"message"`
		} `json:"problems"`
		Truncated bool     `json:"truncated"`
		Skipped   []string `json:"skipped"`
	}
	if err := s.get(ctx, path, &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	switch {
	case len(d.Problems) > 0:
		t.line("En @%d hay %d cosa(s) que arreglar:", d.Tx, len(d.Problems))
	case len(d.Checked) > 0:
		t.line("En @%d la configuración está bien (%d archivo(s) mirado(s)).", d.Tx, len(d.Checked))
	default:
		t.line("En @%d el proyecto no tiene archivos de configuración que jighub lea.", d.Tx)
	}
	t.open()
	for _, p := range d.Problems {
		where := t.path(p.Path)
		if p.Line > 0 {
			where += ":" + strconv.Itoa(p.Line)
		}
		t.line("- %s: %s", where, t.inline(p.Message, 400))
	}
	t.close()
	if d.Truncated {
		t.line("Hay más de las que se dan: arregla estas y vuelve a mirar.")
	}
	for _, w := range d.Skipped {
		t.line("Sin mirar: %s.", w)
	}
	return t.finish(), nil
}
