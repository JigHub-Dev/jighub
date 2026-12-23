package proposals

// Con «pedir revisión a los responsables» encendido, una propuesta que queda lista (al abrirla o al salir de borrador) pide
// sola la revisión a los de CODEOWNERS (sugeridos.go), como GitHub. A un equipo, a una sola de sus personas (review.ByLoad),
// o a las que diga su reparto si lo tiene encendido (review.Split), sin pasar de autoOwnersMax en total.
// Una versión nueva solo pide a quien no respondía de nada en la anterior: así no vuelve una petición que alguien retiró.
// No se pide a quien puso algo en la propuesta: su visto bueno no contaría.
// Es un aviso, no un requisito: lo que hace falta para unir no cambia, y un fallo aquí no impide abrir la propuesta.

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"

	"jighub/internal/antes"
	"jighub/internal/authz"
	"jighub/internal/review"
	"jighub/internal/store"
)

// autoOwnersMax son las peticiones que salen solas como mucho: un CODEOWNERS enorme no llena de avisos a media organización.
const autoOwnersMax = 5

// askVersionOwners es askOwners tras subir una versión: before son las rutas de la anterior.
func (s *Service) askVersionOwners(ctx context.Context, p store.Project, u store.User, before Proposal) {
	set, err := s.ReviewSettings(ctx, p)
	if err != nil || !set.AskOwners {
		return
	}
	files, err := s.Files(ctx, before, before.Rev)
	if err != nil {
		slog.Warn("pedir revisión a los responsables", "proyecto", p.Slug, "propuesta", before.Number, "error", err)
		return
	}
	seen := map[string]bool{}
	for _, f := range files {
		seen[f.Path] = true
		if f.OldPath != "" {
			seen[f.OldPath] = true
		}
	}
	s.askOwners(ctx, p, u, before.Number, seen)
}

// askOwners pide la revisión en nombre de u, quien abrió la propuesta, la sacó de borrador o subió la versión. Con seen, quien
// responde de alguna de esas rutas se salta.
func (s *Service) askOwners(ctx context.Context, p store.Project, u store.User, number int, seen map[string]bool) {
	if s.access == nil {
		return
	}
	warn := func(err error) {
		slog.Warn("pedir revisión a los responsables", "proyecto", p.Slug, "propuesta", number, "error", err)
	}
	set, err := s.ReviewSettings(ctx, p)
	if err != nil {
		warn(err)
		return
	}
	if !set.AskOwners {
		return
	}
	pr, err := s.Get(ctx, p, number)
	if err != nil {
		warn(err)
		return
	}
	if pr.State != StateOpen || pr.Draft {
		return
	}
	found, err := s.SuggestedOwners(ctx, p, pr)
	if err != nil {
		warn(err)
		return
	}
	may := func(x store.User) bool {
		return s.access.Can(ctx, authz.ActorOf(x), authz.ProjectLand, authz.ProjectRes(p))
	}
	asked := 0
	for _, o := range found.Owners {
		if asked >= autoOwnersMax {
			break
		}
		if o.Status != "" || slices.ContainsFunc(o.Paths, func(path string) bool { return seen[path] }) {
			continue
		}
		if o.Team {
			org, team, _ := strings.Cut(o.Owner, "/")
			rule, err := review.TeamRule(ctx, s.q, p.OrgID, u, o.Owner)
			if err != nil && !errors.Is(err, review.ErrNoTeam) {
				warn(err)
			}
			n, _, err := s.askTeamReview(ctx, p, pr, u, org, team, !rule.On(), autoOwnersMax-asked, may)
			if err != nil {
				warn(err)
			}
			asked += n
			continue
		}
		target, err := antes.User(ctx, s.q, o.Owner)
		if err != nil {
			warn(err)
			continue
		}
		if target.ID == u.ID || !may(target) {
			continue
		}
		if _, related, err := s.ReviewRelation(ctx, p, target, pr); err != nil {
			warn(err)
			continue
		} else if related {
			continue
		}
		done, err := s.AskReview(ctx, p, pr, u, target)
		if err != nil {
			warn(err)
		} else if done {
			asked++
		}
	}
}
