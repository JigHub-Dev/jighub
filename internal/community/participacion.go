package community

import (
	"context"
	"errors"
	"time"

	"jighub/internal/store"
)

// Cómo está la participación en un proyecto, para quien va a escribir en él: lo que un agente lee antes de intentarlo. Solo lectura;
// moderar es cosa de personas.

// ActiveLimitInfo es un límite vigente, sin el motivo ni quién lo puso (eso lo ven quienes moderan).
type ActiveLimitInfo struct {
	Scope   string    `json:"scope"` // project u org
	Kind    string    `json:"kind"`  // sin-lands, recien-llegados o miembros
	NewDays int       `json:"new_days,omitempty"`
	Until   time.Time `json:"until"`
}

// ActiveLimits son los límites vigentes del proyecto y de su organización.
func (s *Service) ActiveLimits(ctx context.Context, p store.Project) ([]ActiveLimitInfo, error) {
	out := []ActiveLimitInfo{}
	for _, x := range []struct {
		scope string
		read  func() (Limit, error)
	}{
		{"project", func() (Limit, error) { return s.ActiveLimit(ctx, p.ID) }},
		{"org", func() (Limit, error) { return s.ActiveOrgLimit(ctx, p.OrgID) }},
	} {
		l, err := x.read()
		if errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		i := ActiveLimitInfo{Scope: x.scope, Kind: l.Kind, Until: l.ExpiresAt.UTC()}
		if l.Kind == LimitNewcomers {
			i.NewDays = l.NewDays
		}
		out = append(out, i)
	}
	return out, nil
}

// MayParticipate dice qué puede hacer la cuenta en el proyecto ahora mismo y, por cada cosa frenada, por qué (el mismo mensaje que
// daría intentarlo). member es lo que ya se sabe de su rol.
func (s *Service) MayParticipate(ctx context.Context, p store.Project, u store.User, member bool) (can map[Action]bool, why []string, err error) {
	blocked := false
	if !member {
		if blocked, err = s.BlockedInProject(ctx, p.ID, u); err != nil {
			return nil, nil, err
		}
	}
	can, seen := map[Action]bool{}, map[string]bool{}
	for _, act := range []Action{ActComment, ActPropose, ActDiscussion} {
		if blocked {
			can[act] = false
			continue
		}
		gerr := s.GateAs(ctx, p, u, act, member)
		if gerr != nil && !IsUser(gerr) {
			return nil, nil, gerr
		}
		can[act] = gerr == nil
		if gerr != nil && !seen[gerr.Error()] {
			seen[gerr.Error()] = true
			why = append(why, gerr.Error())
		}
	}
	if blocked {
		why = append(why, "Quien mantiene este proyecto limitó tu participación: puedes leerlo, no participar.") // idioma: no
	}
	return can, why, nil
}
