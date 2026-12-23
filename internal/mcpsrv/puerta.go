package mcpsrv

import (
	"context"
	"strings"
	"time"
)

// Si ahora se puede entrar cambios, y por qué no (horario del agente y los demás frenos). Todo lo decide /api/v1.

type canLandInput struct {
	Project string `json:"project" jsonschema:"organización/proyecto"`
}

func (s *session) canLand(ctx context.Context, in canLandInput) (string, error) {
	base, err := projectPath(in.Project)
	if err != nil {
		return "", err
	}
	var got struct {
		CanLand bool `json:"can_land"`
		Reasons []struct {
			Reason string `json:"reason"`
		} `json:"reasons"`
		Until      *time.Time `json:"until"`
		TrunkRules []struct {
			Reason string `json:"reason"`
		} `json:"trunk_rules"`
	}
	if err := s.get(ctx, base+"/land-status", &got); err != nil {
		return "", err
	}
	if got.CanLand {
		yes := "Sí: ahora puedes entrar cambios en " + in.Project + "."
		for _, r := range got.TrunkRules {
			yes += "\n- No en cualquier tronco: " + r.Reason
		}
		return yes, nil
	}
	var why []string
	for _, r := range got.Reasons {
		why = append(why, "- "+r.Reason)
	}
	out := "No: ahora no puedes entrar cambios en " + in.Project + ". Leer sí.\n" + strings.Join(why, "\n")
	if got.Until != nil {
		out += "\nComo pronto, a partir del " + got.Until.Format(time.RFC3339) + "."
	}
	return out, nil
}
