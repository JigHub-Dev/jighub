package community

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// FollowScope lee lo que sigue `user`, ya recortado a lo que puede ver: es la entrada de Feed para el resumen semanal.
// `actor` es quien pide; `visible` son los proyectos que puede leer.
func (s *Service) FollowScope(ctx context.Context, actor authz.Actor, user uuid.UUID, visible []store.Project, days int) (FeedInput, error) {
	ids := make([]uuid.UUID, len(visible))
	for i, p := range visible {
		ids[i] = p.ID
	}
	in := FeedInput{Viewer: user, Visible: ids, Days: days}

	users, err := s.q.ListFollowedUsers(ctx, store.ListFollowedUsersParams{FollowerID: user, Limit: 200})
	if err != nil {
		return in, err
	}
	for _, f := range users {
		who, err := s.q.GetUser(ctx, f.ID)
		if err != nil || !s.CanSeeProfile(ctx, actor, who) {
			continue // un perfil que ya no se puede ver no deja ver lo que hace
		}
		fam := []store.User{who}
		if who.Kind != "agent" {
			if fam, err = s.Family(ctx, who.ID); err != nil {
				return in, err
			}
		}
		famIDs := make([]uuid.UUID, len(fam))
		for i, m := range fam {
			famIDs[i] = m.ID
		}
		in.Accounts = append(in.Accounts, FeedAccount{Handles: s.JigNames(ctx, fam), UserIDs: famIDs})
	}

	orgs, err := s.q.ListFollowedOrgs(ctx, store.ListFollowedOrgsParams{FollowerID: user, Limit: 200})
	if err != nil {
		return in, err
	}
	followed := map[uuid.UUID]bool{}
	for _, o := range orgs {
		followed[o.ID] = true
		in.OrgIDs = append(in.OrgIDs, o.ID)
	}
	for _, p := range visible {
		if followed[p.OrgID] {
			in.OrgProjects = append(in.OrgProjects, p.ID)
		}
	}
	return in, nil
}
