package proposals

// Lo que rige en la revisión de un proyecto es lo suyo endurecido con lo que pide su organización
// (internal/accounts/reglas_vistos.go). Se edita lo del proyecto (ProjectReviewSettings); lo demás mira ReviewSettings.

import (
	"context"

	"jighub/internal/accounts"
	"jighub/internal/db"
	"jighub/internal/store"
)

// Under son los ajustes con el suelo de la organización encima: nunca quedan por debajo.
func (r ReviewSettings) Under(f accounts.ReviewFloor) ReviewSettings {
	if f.MinApprovals > 0 {
		if !r.Required { // el número de un proyecto que no pide visto bueno no cuenta
			r.Required, r.MinApprovals = true, f.MinApprovals
		}
		r.MinApprovals = max(r.MinApprovals, f.MinApprovals)
	}
	r.DismissOnPush = r.DismissOnPush || f.DismissOnPush
	return r
}

// ReviewSettings son los ajustes de revisión que rigen en el proyecto.
func (s *Service) ReviewSettings(ctx context.Context, p store.Project) (ReviewSettings, error) {
	out, err := s.ProjectReviewSettings(ctx, p)
	if err != nil || s.pool == nil {
		return out, err
	}
	floor, err := accounts.ReviewFloorOf(ctx, db.Joined{Pool: s.pool}, p.OrgID)
	if err != nil {
		return ReviewSettings{}, err
	}
	return out.Under(floor), nil
}
