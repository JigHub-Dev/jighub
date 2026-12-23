package mcpsrv

// Las reglas y políticas de una organización (GET /api/v1/orgs/{org}/rules), solo lectura: cambiarlas lo hace una persona.

import (
	"context"
	"strconv"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type orgRulesInput struct {
	Org string `json:"org" jsonschema:"organización (nombre corto)"`
	textInput
}

func registerOrgRules(srv *mcp.Server, s *session) {
	add(srv, "org_rules", "Reglas de una organización", "Lo que una organización exige a proyectos y miembros. Se cambia en la web.", true, s.orgRules)
}

func (s *session) orgRules(ctx context.Context, in orgRulesInput) (string, error) {
	base, err := orgPath(in.Org)
	if err != nil {
		return "", err
	}
	var d struct {
		MaxVisibility           string `json:"max_visibility"`
		RequireReview           bool   `json:"require_review"`
		MinApprovals            int    `json:"min_approvals"`
		DismissOnPush           bool   `json:"dismiss_on_push"`
		MaxTokenDays            *int   `json:"max_token_days"`
		RequireStrongAuth       bool   `json:"require_strong_auth"`
		RequireVerifiedDomain   bool   `json:"require_verified_domain"`
		SessionMaxHours         int    `json:"session_max_hours"`
		VerifiedDomainEmailOnly bool   `json:"verified_domain_email_only"`
	}
	if err := s.get(ctx, base+"/rules", &d); err != nil {
		return "", err
	}
	yes := func(on bool) string {
		if on {
			return "sí"
		}
		return "no"
	}
	days, hours := "sin tope", "sin límite"
	if d.MaxTokenDays != nil {
		days = strconv.Itoa(*d.MaxTokenDays) + " días"
	}
	if d.SessionMaxHours > 0 {
		hours = strconv.Itoa(d.SessionMaxHours) + " horas (no afecta a tokens ni agentes)"
	}
	t := newText(ctx, in.textInput)
	t.line("- Visibilidad máxima: %s", t.inline(d.MaxVisibility, 40))
	t.line("- Revisión exigida: %s", yes(d.RequireReview))
	if d.MinApprovals > 0 {
		t.line("- Vistos buenos para unir, en todos los proyectos: %d", d.MinApprovals)
	}
	t.line("- El visto bueno cae con una versión nueva: %s", yes(d.DismissOnPush))
	t.line("- Vida máxima de un token: %s", days)
	t.line("- Segundo paso o passkey obligatorio: %s", yes(d.RequireStrongAuth))
	t.line("- Miembros solo de sus dominios verificados: %s", yes(d.RequireVerifiedDomain))
	t.line("- Duración máxima de la sesión web: %s", hours)
	t.line("- Avisos por correo solo a sus dominios verificados: %s", yes(d.VerifiedDomainEmailOnly))
	return t.finish(), nil
}
