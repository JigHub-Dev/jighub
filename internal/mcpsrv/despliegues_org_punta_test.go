package mcpsrv

import (
	"strings"
	"testing"
)

// Cada entorno dice desde cuándo tiene lo puesto y por dónde va la punta, si ya se quedó atrás.
func TestEntornosDeOrganizacionDicenLoAtrasado(t *testing.T) {
	var seen []string
	s, ctx := conversationAPI(map[string]string{
		"GET /api/v1/orgs/a/environments": `{"data":[{"project":"a/web","environment":"produccion","tx":41,"deployed_by":"ana","deployed_at":"2026-12-10T10:00:00Z","trunk_tip":60},
			{"project":"a/api","environment":"produccion","tx":7,"deployed_by":"ana","trunk_tip":7}]}`,
	}, &seen)
	out, err := s.listOrgEnvironments(ctx, orgEnvironmentsInput{Org: "a"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "2026-12-10") || !strings.Contains(out, "la punta va en @60") || strings.Contains(out, "la punta va en @7") {
		t.Errorf("entornos:\n%s", out)
	}
}
