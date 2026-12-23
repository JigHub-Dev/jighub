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
		return audit.Write(ctx, q, audit.Event{Action: audit.PublicReads, ResourceKind: "instance", ResourceID: politica.SettingPublicReads, IP: c.IP,
			Detail: map[string]any{"encendido": on}}.By(c.Actor))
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
			if _, err := s.ApplyVisibility(ctx, c.Actor.Handle, p.JigdProject); err == nil {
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
