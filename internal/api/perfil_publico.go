package api

// Lo que la web enseña de un perfil ajeno además de las cifras (web/perfiles.go): estado, enlaces, fijados, presentación, sus
// agentes, sus organizaciones e insignias. Va dentro de GET /api/v1/users/{user}, con las mismas reglas de visibilidad que la
// página: quien no ve un proyecto, una organización o un agente no lo recibe.

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

type accountOrgJSON struct {
	Org  string `json:"org"`
	Name string `json:"name"`
}

type accountBadgeJSON struct {
	Key    string `json:"key"`
	Name   string `json:"name"`
	Detail string `json:"detail"` // el hecho concreto del que sale
	Since  string `json:"since,omitempty"`
	URL    string `json:"url,omitempty"`
}

// publicExtras completa out. who ya pasó por profileTarget; fam es la cuenta y, si es persona, sus agentes; actor es quien mira
// el perfil (anónimo sin `user.read`); ids son los proyectos que quien llama puede leer.
func (a *API) publicExtras(ctx context.Context, com *community.Service, c caller, actor authz.Actor, viewer *store.User, who store.User, fam []store.User, ids []uuid.UUID, out *profileJSON) error {
	out.Links, out.Pins, out.Agents, out.Organizations, out.Badges = []ownLinkJSON{}, []string{}, []accountRefJSON{}, []accountOrgJSON{}, []accountBadgeJSON{}

	st, err := com.StatusOf(ctx, who.ID)
	if err != nil {
		return err
	}
	if !st.Empty() {
		out.Status = &ownStatusJSON{Message: st.Message, Availability: st.Availability}
		if !st.ExpiresAt.IsZero() {
			out.Status.ExpiresAt = &st.ExpiresAt
		}
	}
	links, err := com.LinksOf(ctx, who.ID)
	if err != nil {
		return err
	}
	for _, l := range links {
		out.Links = append(out.Links, ownLinkJSON{Label: l.Label, URL: l.URL})
	}

	names, err := a.projectNames(ctx, c.actor)
	if err != nil {
		return err
	}
	pins, err := com.Pins(ctx, community.UserOwner(who.ID))
	if err != nil {
		return err
	}
	out.Pins = named(pins, names)

	// El README sale del proyecto `perfil` si existe; si quien pide no lo lee, no va ni el guardado (como en la web).
	home := false
	org, err := a.d.Q.GetOrgBySlug(ctx, who.Handle)
	if err == nil {
		_, err = a.d.Q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: who.ID})
	}
	if err == nil {
		var p store.Project
		if p, err = a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: profileHome}); err == nil {
			home = true
			if p.JigdDoubtMs == nil && a.d.Authz.Can(ctx, c.actor, authz.ProjectRead, authz.ProjectRes(p)) {
				out.ReadmeProject = org.Slug + "/" + p.Slug
			}
		}
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if !home {
		out.Readme = who.ProfileReadme
	}

	// Sus agentes: los publicados. La propia persona ve todos los suyos.
	self := viewer != nil && viewer.ID == who.ID
	if who.Kind != "agent" {
		for _, ag := range fam {
			if ag.ID == who.ID || !self && (!ag.AgentPublic || ag.DisabledAt.Valid) {
				continue
			}
			out.Agents = append(out.Agents, accountRefJSON{Kind: "agent", Handle: ag.Handle, DisplayName: ag.DisplayName, URL: a.webURL("/u/" + ag.Handle)})
		}
		orgs, err := a.d.Q.ListOrgsOnProfile(ctx, who.ID)
		if err != nil {
			return err
		}
		for _, m := range orgs {
			shown, err := com.OrgShown(ctx, actor, m.ID)
			if err != nil {
				return err
			}
			if shown {
				out.Organizations = append(out.Organizations, accountOrgJSON{Org: m.Slug, Name: m.Name})
			}
		}
	}

	// Lo propio no cuenta como aporte en las insignias: son los proyectos de las organizaciones donde la cuenta es dueña.
	mine, err := a.d.Q.ListOrgsForUser(ctx, community.Root(who))
	if err != nil {
		return err
	}
	owns := map[uuid.UUID]bool{}
	for _, o := range mine {
		if o.Role == "owner" {
			owns[o.ID] = true
		}
	}
	var own []uuid.UUID
	if len(owns) > 0 {
		visible, err := a.d.Authz.VisibleProjects(ctx, c.actor)
		if err != nil {
			return err
		}
		for _, p := range visible {
			if owns[p.OrgID] {
				own = append(own, p.ID)
			}
		}
	}
	badges, err := com.Badges(ctx, community.BadgeScope{Who: who, Family: fam, Visible: ids, Own: own, AsPerson: who.Kind != "agent"})
	if err != nil {
		return err
	}
	for _, b := range badges {
		row := accountBadgeJSON{Key: b.Key, Name: b.Name, Detail: b.Detail}
		if !b.Since.IsZero() {
			row.Since = b.Since.UTC().Format("2006-01-02")
		}
		if b.Href != "" {
			row.URL = a.webURL(b.Href)
		}
		out.Badges = append(out.Badges, row)
	}
	return nil
}
