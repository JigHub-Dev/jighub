package mcpsrv

// Los cargos de una organización. Solo lectura: darlos es de un dueño en la web.

import (
	"context"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type orgDutiesInput struct {
	Org string `json:"org" jsonschema:"organización (nombre corto)"`
}

func registerOrgDuties(srv *mcp.Server, s *session) {
	add(srv, "org_duties", "Cargos de una organización", "Quién lleva la seguridad o la facturación de una organización sin ser dueño. Solo lectura.", true, s.orgDuties)
}

func (s *session) orgDuties(ctx context.Context, in orgDutiesInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	var rows []struct {
		Duty   string `json:"duty"`
		Handle string `json:"handle"`
		Name   string `json:"display_name"`
	}
	if err := s.get(ctx, base+"/duties", &rows); err != nil {
		return "", err
	}
	t := newText(ctx, textInput{})
	t.line("Cargos de %s (%d):", in.Org, len(rows))
	t.open()
	for _, x := range rows {
		t.line("- %s · @%s · %s", t.inline(x.Duty, 20), t.inline(x.Handle, 80), t.inline(x.Name, 80))
	}
	t.close()
	return t.finish(), nil
}
