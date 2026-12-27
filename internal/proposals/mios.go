package proposals

// Los archivos de los que alguien responde según CODEOWNERS: por su nombre (también el de antes) o el de un equipo suyo.

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/antes"
	"jighub/internal/codeowners"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Owned es la respuesta: con HasFile falso no hay CODEOWNERS; Unread dice por qué no se pudo leer entero.
type Owned struct {
	HasFile bool
	Unread  string
	Paths   []string // de los archivos pedidos, los de esa persona
}

// OwnedPaths dice cuáles de files son de userID según el CODEOWNERS de la raíz en tx. Un renombre cuenta por sus dos rutas.
func (s *Service) OwnedPaths(ctx context.Context, p store.Project, tx uint64, userID uuid.UUID, files []Change) (Owned, error) {
	var out Owned
	b, info, err := s.jig.ReadFile(ctx, p.JigdProject, tx, "CODEOWNERS", ownersLimit)
	switch {
	case jigd.IsNotFound(err):
		return out, nil
	case err != nil:
		return out, err
	}
	out.HasFile = true
	if info.Size > ownersLimit || int64(len(b)) < info.Size {
		out.Unread = "pesa demasiado o llegó incompleto" // idioma: no (solo la API y jh)
		return out, nil
	}
	file := codeowners.Parse(string(b))
	if file.Cut {
		out.Unread = file.CutWhy
		return out, nil
	}
	org, err := s.q.GetOrg(ctx, p.OrgID)
	if err != nil {
		return out, err
	}
	oldSlugs, err := antes.OrgSlugs(ctx, s.q, org.ID, org.Slug)
	if err != nil {
		return out, err
	}
	slugs, err := s.q.ListTeamSlugsReaching(ctx, store.ListTeamSlugsReachingParams{OrgID: org.ID, UserID: userID})
	if err != nil {
		return out, err
	}
	teams := make(map[string]bool, len(slugs))
	for _, t := range slugs {
		teams[strings.ToLower(t)] = true
	}
	known := map[string]bool{}
	mine := func(owner string) (bool, error) {
		key := strings.ToLower(owner)
		if is, seen := known[key]; seen {
			return is, nil
		}
		is := false
		if slug, team, ok := strings.Cut(key, "/"); ok {
			is = (slug == strings.ToLower(org.Slug) || slices.Contains(oldSlugs, slug)) && teams[team]
		} else {
			u, err := antes.User(ctx, s.q, owner)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
			case err != nil:
				return false, err
			default:
				is = u.ID == userID
			}
		}
		known[key] = is
		return is, nil
	}
	for _, f := range files {
		for _, path := range []string{f.Path, f.OldPath} {
			if path == "" {
				continue
			}
			owners, _, _ := file.Owners(path)
			found := false
			for _, o := range owners {
				is, err := mine(o)
				if err != nil {
					return out, err
				}
				found = found || is
			}
			if found {
				out.Paths = append(out.Paths, f.Path)
				break
			}
		}
	}
	return out, nil
}
