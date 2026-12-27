package web

// Las cifras del parte diario al chat (internal/webhooks/diario.go): las de «Mientras no mirabas» (internal/parte), sin nada de
// su texto ni su gasto.

import (
	"context"
	"errors"
	"time"

	"jighub/internal/authz"
	"jighub/internal/parte"
	"jighub/internal/store"
	"jighub/internal/vistazo"
	"jighub/internal/webhooks"
)

func (s *Server) dailyFigures(ctx context.Context, actor authz.Actor, p store.Project, since, until time.Time) (webhooks.DailyFigures, error) {
	rep, ok, err := s.swarmReportSources().One(ctx, actor, p, parte.Period{Since: since.UTC(), Until: until.UTC(), Basis: parte.BasisSince})
	if err == nil && !ok {
		err = errors.New("quien encendió el parte no es miembro del proyecto") // idioma: no (va al registro)
	}
	if err != nil {
		return webhooks.DailyFigures{}, err
	}
	return dailyCount(rep, since), nil
}

// dailyCount cuenta como el correo de «Hoy» (hoy_correo.go): lo que ya esperaba o estaba atascado antes de since se cuenta,
// pero por sí solo no es algo que haya pasado.
func dailyCount(rep parte.Report, since time.Time) webhooks.DailyFigures {
	f := webhooks.DailyFigures{Waiting: len(rep.Needs)}
	for _, p := range rep.Needs {
		f.Happened = f.Happened || p.Since.After(since)
	}
	for _, p := range rep.Projects {
		f.Landed += p.Lands
		f.Reverted += p.Reverts
		f.Red += len(p.Red)
		f.Partial = f.Partial || len(p.Missing) > 0
		for _, x := range p.Red {
			f.RedOpen = f.RedOpen || x.Open
			f.Happened = f.Happened || x.Opened.After(since) || x.Closed.After(since)
		}
	}
	f.Happened = f.Happened || f.Landed+f.Reverted > 0
	for _, p := range rep.Stuck {
		if p.Kind == vistazo.Red && f.Red > 0 { // ya va contado como rojo
			continue
		}
		f.Stuck++
		f.Happened = f.Happened || p.Since.After(since)
	}
	return f
}
