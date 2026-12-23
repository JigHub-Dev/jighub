package web

import (
	"context"
	"log/slog"
	"math"
	"net/url"

	"jighub/internal/deployments"
	"jighub/internal/store"
)

// En qué versión publicada salió un cambio (lo que GitHub enseña bajo el commit). Con un tronco lineal es la primera versión
// cortada en ese @N o después; las de un tronco de versión, si su corte lo tiene (releases.Containing).

// ReleaseRef es una versión nombrada desde la página de un cambio.
type ReleaseRef struct {
	Tag, Href  string
	Prerelease bool
}

// ChangeReleases dice dónde salió un cambio.
type ChangeReleases struct {
	First    *ReleaseRef // la primera que lo incluye
	Stable   *ReleaseRef // la primera que no es preliminar; puede ser la misma
	Reverted bool        // hoy está revertido: si no salió, ya no saldrá
}

// Salida es lo que se sabe de dónde está ya un cambio fuera de su página: en un issue cerrado y en una propuesta unida.
type Salida struct {
	Releases *ChangeReleases
	Envs     []deployments.Presence // solo para miembros: los entornos no se publican
}

// salidaDe es nil si no hay nada que decir. Un fallo se anota y la página sale sin ello.
func (s *Server) salidaDe(ctx context.Context, ref ProjectRef, u *store.User, tx uint64) *Salida {
	out := &Salida{}
	var err error
	if out.Releases, err = s.changeReleases(ctx, ref, tx); err != nil {
		slog.WarnContext(ctx, "versiones: no se pudo saber en cuál salió un cambio", "error", err)
	}
	if s.deploys != nil && s.isMember(ctx, ref.Project, u) {
		if out.Envs, err = s.deploys.Where(ctx, ref.Project, tx); err != nil {
			slog.WarnContext(ctx, "despliegues: no se pudo saber dónde está un cambio", "error", err)
		}
	}
	if out.Releases == nil && len(out.Envs) == 0 {
		return nil
	}
	return out
}

// changeReleases es nil cuando el proyecto no tiene nada que decir: ninguna versión estable publicada y ninguna que lo incluya.
func (s *Server) changeReleases(ctx context.Context, ref ProjectRef, tx uint64) (*ChangeReleases, error) {
	reverts, err := s.q.RevertsFrom(ctx, store.RevertsFromParams{ProjectID: ref.Project.ID, Since: int64(tx)})
	if err != nil {
		return nil, err
	}
	out := &ChangeReleases{Reverted: deployments.Undone(reverts, tx, math.MaxInt64)}
	found, err := s.rels.Containing(ctx, ref.Project, tx, nil, func(upTo uint64) bool { return !deployments.Undone(reverts, tx, upTo) })
	if err != nil {
		return nil, err
	}
	if found.TrunkErr != nil {
		slog.WarnContext(ctx, "versiones: no se pudo saber de las de un tronco", "proyecto", ref.Project.Slug, "error", found.TrunkErr)
		if found.First == nil { // sin saberlo no se dice que no salió
			return nil, nil
		}
	}
	link := func(r *store.ReleasesContainingRow) *ReleaseRef {
		if r == nil {
			return nil
		}
		return &ReleaseRef{Tag: r.Tag, Href: ref.Base() + "/versiones/" + url.PathEscape(r.Tag), Prerelease: r.Prerelease}
	}
	out.First, out.Stable = link(found.First), link(found.Stable)
	if out.First == nil {
		if latest, err := s.rels.Latest(ctx, ref.Project.ID); err != nil || latest == nil {
			return nil, err
		}
	}
	return out, nil
}
