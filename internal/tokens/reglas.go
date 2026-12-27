package tokens

// Tope de días de las reglas de organización al emitir y al rotar (docs/diseno/reglas-de-organizacion.md). Lo que rige al usar
// un token lo mira authz (internal/authz/reglas.go).

import (
	"context"
	"time"

	"github.com/google/uuid"

	"jighub/internal/politica"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// dayCap es el tope más corto de lo que el token nombra: sus proyectos y la organización de un agente suyo; sin lista de
// proyectos, además, las organizaciones del titular y de quien responde por él. 0 es sin tope.
func (s *Service) dayCap(ctx context.Context, owner store.User, projects []uuid.UUID) (time.Duration, error) {
	all := rls.Maintenance(ctx, "reglas: tope de días de lo que alcanza un token") // idioma: no: motivo para los registros
	orgs := []uuid.UUID{}
	if owner.ResponsibleOrgID != nil {
		orgs = append(orgs, *owner.ResponsibleOrgID)
	}
	if len(projects) == 0 {
		people := []uuid.UUID{owner.ID}
		if owner.ResponsibleUserID != nil {
			people = append(people, *owner.ResponsibleUserID)
		}
		for _, id := range people {
			rows, err := s.q.ListOrgsForUser(all, id)
			if err != nil {
				return 0, err
			}
			for _, o := range rows {
				orgs = append(orgs, o.ID)
			}
		}
	}
	days, err := s.q.MinTokenDays(all, store.MinTokenDaysParams{Orgs: orgs, Projects: projects})
	return time.Duration(days) * 24 * time.Hour, err
}

// createTTL decide cuánto dura un token nuevo. Sin plazo pedido, el normal acortado al tope. Un plazo pedido solo se rechaza
// por lo que el token nombra: uno sin lista vale en lo demás, y donde hay un tope más corto no sirve.
func (s *Service) createTTL(ctx context.Context, owner store.User, projects []uuid.UUID, asked time.Duration) (time.Duration, error) {
	most, err := s.dayCap(ctx, owner, projects)
	if err != nil {
		return 0, err
	}
	if asked == 0 {
		if most > 0 {
			return min(DefaultTTL, most), nil
		}
		return DefaultTTL, nil
	}
	instance, err := politica.Read(ctx, s.q)
	if err != nil {
		return 0, err
	}
	if life := instance.TokenLife(); life > 0 && asked > life {
		return 0, badWith(func(ctx context.Context) string {
			return textos.CuentasTokensInstalacionDias.T(ctx, int(instance.MaxTokenDays))
		})
	}
	if most > 0 && asked > most && (len(projects) > 0 || owner.ResponsibleOrgID != nil) {
		return 0, badWith(func(ctx context.Context) string { return textos.CuentasTokensOrgDias.T(ctx, int(most.Hours()/24)) })
	}
	return asked, nil
}
