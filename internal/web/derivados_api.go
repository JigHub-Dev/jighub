package web

import (
	"context"
	"errors"
	"log/slog"

	"github.com/google/uuid"

	"jighub/internal/api"
	"jighub/internal/community"
	"jighub/internal/config"
	"jighub/internal/proposals"
	"jighub/internal/quota"
	"jighub/internal/store"
)

// forkHooks son los servicios que derivar usa, desde la web y desde la API. Van como funciones porque se conectan más tarde.
func (s *Server) forkHooks() community.ForkHooks {
	return community.ForkHooks{
		Explain: func(ctx context.Context, org, viewer uuid.UUID, need int64) string {
			return s.space.ExplainIn(ctx, org, viewer, need)
		},
		Confirm: func(ctx context.Context, jigdProject string) { s.accounts.ConfirmClosed(ctx, jigdProject) },
	}
}

// wireForks da a la API derivar y traer.
func (s *Server) wireForks() {
	s.api.SetForks(api.ForkTools{Jig: s.jd, Cloud: s.cfg.Mode == config.ModeCloud, Hooks: s.forkHooks(), Props: s.props,
		Hold: func(ctx context.Context, org, project uuid.UUID, by store.User, bytes int64) (func(bool), error) {
			done, err := s.space.HoldLand(ctx, org, project, bytes)
			if err == nil {
				return done, nil
			}
			var full *quota.Exceeded
			if !errors.As(err, &full) {
				slog.ErrorContext(ctx, "traer: no se pudo comprobar el espacio", "error", err)
				return nil, proposals.Refuse("No se pudo comprobar el espacio. Inténtalo de nuevo en un momento.") // idioma: no (API)
			}
			msg := "No entró: " + full.Error() // idioma: no (API)
			if !full.Installation {
				if why := s.space.ExplainIn(ctx, org, by.ID, int64(full.Add)<<20); why != "" {
					msg = "No entró: " + why // idioma: no (API); ya dice qué ocupa: no se repite
				}
			}
			return nil, proposals.Refuse(msg)
		}})
}
