package accounts

import (
	"context"
	"log/slog"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/politica"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// SetPublicReads mueve el interruptor «clonar sin cuenta» de la instalación y lo escribe en jig en cada proyecto público. Apagar
// es al momento. pending son los que jig no confirmó: se reintentan solos.
func (s *Service) SetPublicReads(ctx context.Context, c Caller, on bool) (pending int, err error) {
	if err := s.mustAdmin(ctx, c, politica.SettingPublicReads); err != nil {
		return 0, err
	}
	return s.setPublicReads(ctx, c.Actor.Handle, on, audit.Event{IP: c.IP}.By(c.Actor), map[string]any{})
}

// SetPublicReadsFromServer es SetPublicReads para la orden `jighub admin lecturas`: no hay cuenta que comprobar, así que en
// la auditoría queda como el sistema (`via: terminal`) y en jig escribe la identidad de servicio de jighub.
func (s *Service) SetPublicReadsFromServer(ctx context.Context, on bool) (pending int, err error) {
	return s.setPublicReads(ctx, "", on, audit.Event{ActorKind: "system"}, map[string]any{"via": "terminal"})
}

// setPublicReads hace el cambio ya autorizado: actor es con quién se escribe en jig («» la identidad de servicio), e trae quién
// lo hizo y detail lo que se añade a «encendido».
func (s *Service) setPublicReads(ctx context.Context, actor string, on bool, e audit.Event, detail map[string]any) (pending int, err error) {
	value := "false"
	if on {
		value = "true"
		limits, err := politica.Read(ctx, s.q)
		if err != nil {
			return 0, err
		}
		if limits.PrivateMode || limits.MaxVisibility != politica.Public {
			return 0, invalid("La instalación está en modo privado o limita la visibilidad: sin cuenta no se puede leer nada.")
		}
	}
	err = s.tx(ctx, nil, func(q *store.Queries) error {
		if err := q.SetInstanceSetting(ctx, store.SetInstanceSettingParams{Key: politica.SettingPublicReads, Value: value}); err != nil {
			return err
		}
		detail["encendido"] = on
		e.Action, e.ResourceKind, e.ResourceID, e.Detail = audit.PublicReads, "instance", politica.SettingPublicReads, detail
		return audit.Write(ctx, q, e)
	})
	if err != nil {
		return 0, err
	}
	// La fila ya está guardada: lo que sigue no se deja a medias porque quien pidió se vaya.
	ctx = rls.Maintenance(context.WithoutCancel(ctx), "lecturas sin cuenta: se escribe en jig cada proyecto público")
	projects, err := s.q.ListAllProjects(ctx)
	if err != nil {
		return 0, err
	}
	seen, hung := map[string]bool{}, false
	for _, p := range projects {
		if p.Visibility != authz.VisPublic || Replaced(p.JigdProject) || p.JigdDoubtMs != nil || seen[p.JigdProject] {
			continue
		}
		seen[p.JigdProject] = true
		if !hung { // con jig colgado no se espera proyecto tras proyecto
			start := time.Now()
			if _, err := s.ApplyVisibility(ctx, actor, p.JigdProject); err == nil {
				continue
			} else {
				slog.WarnContext(ctx, "lecturas sin cuenta: jig no confirmó", "proyecto", p.JigdProject, "error", err)
				hung = time.Since(start) >= jigSlow
			}
		}
		pending++
		if on {
			s.CheckLater(ctx, p.JigdProject)
		} else {
			s.CloseFailed(ctx, p.JigdProject)
		}
	}
	return pending, nil
}
