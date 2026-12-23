package community

import (
	"context"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// Lo que una cuenta sigue y observa, ya recortado a lo que puede ver: lo usan la página Actividad, el resumen semanal y
// GET /api/v1/user/activity.

// FollowScope es la entrada de Feed de una cuenta y lo que la web pinta alrededor.
type FollowScope struct {
	In       FeedInput
	Accounts []FeedAccount // las cuentas que sigue con perfil visible
	Follows  int           // cuentas, organizaciones y temas que sigue
}

// FollowScope lee lo que sigue y observa `user`. `actor` es quien pide (con un token, sus límites); `visible` son los
// proyectos que puede leer y `member` dice en cuáles es miembro, que son los únicos de los que se cuentan hechos.
func (s *Service) FollowScope(ctx context.Context, actor authz.Actor, user uuid.UUID, visible []store.Project, member func(store.Project) bool, days int) (FollowScope, error) {
	var sc FollowScope
	byID := make(map[uuid.UUID]store.Project, len(visible))
	ids := make([]uuid.UUID, len(visible))
	for i, p := range visible {
		byID[p.ID], ids[i] = p, p.ID
	}
	sc.In = FeedInput{Viewer: user, Visible: ids, Days: days}

	users, err := s.q.ListFollowedUsers(ctx, store.ListFollowedUsersParams{FollowerID: user, Limit: 200})
	if err != nil {
		return sc, err
	}
	for _, f := range users {
		who, err := s.q.GetUser(ctx, f.ID)
		if err != nil || !s.CanSeeProfile(ctx, actor, who) {
			continue // un perfil que ya no se puede ver no deja ver su actividad
		}
		fam := []store.User{who}
		if who.Kind != "agent" {
			if fam, err = s.Family(ctx, who.ID); err != nil {
				return sc, err
			}
		}
		famIDs := make([]uuid.UUID, len(fam))
		for i, m := range fam {
			famIDs[i] = m.ID
		}
		sc.Accounts = append(sc.Accounts, FeedAccount{UserID: who.ID, Handle: who.Handle, Name: who.DisplayName, Kind: who.Kind, Handles: s.JigNames(ctx, fam), UserIDs: famIDs})
	}
	sc.In.Accounts = sc.Accounts

	orgs, err := s.q.ListFollowedOrgs(ctx, store.ListFollowedOrgsParams{FollowerID: user, Limit: 200})
	if err != nil {
		return sc, err
	}
	followed := map[uuid.UUID]bool{}
	for _, o := range orgs {
		followed[o.ID] = true
		sc.In.OrgIDs = append(sc.In.OrgIDs, o.ID)
	}
	for _, p := range visible {
		if followed[p.OrgID] {
			sc.In.OrgProjects = append(sc.In.OrgProjects, p.ID)
		}
	}
	topics, err := s.FollowedTopics(ctx, user)
	if err != nil {
		return sc, err
	}
	sc.Follows = len(sc.Accounts) + len(orgs) + len(topics)

	watched, err := s.q.ListWatchedProjectIDs(ctx, user)
	if err != nil {
		return sc, err
	}
	for _, id := range watched {
		if _, ok := byID[id]; ok {
			sc.In.Watched = append(sc.In.Watched, id)
		}
	}
	// Lo hecho fuera del código es solo de los miembros, igual que en el proyecto. Se pregunta solo por los que tienen algo.
	recent, err := s.FactProjects(ctx, ids, days)
	if err != nil {
		return sc, err
	}
	for _, id := range recent {
		if p, ok := byID[id]; ok && member(p) {
			sc.In.Member = append(sc.In.Member, id)
		}
	}
	return sc, nil
}
