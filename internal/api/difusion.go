package api

// GET …/badges: las insignias para el README de un proyecto público, con el texto para pegar, y sus feeds Atom. Las
// direcciones y el markdown salen de community (difusion.go), los mismos que enseña la web.

import (
	"net/http"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/secciones"
)

type outreachJSON struct {
	Public bool                     `json:"public"` // las insignias y los feeds solo existen para lo que se ve sin cuenta
	Badges []community.ReadmeShield `json:"badges"`
	Feeds  []community.ProjectFeed  `json:"feeds"`
}

func (a *API) registerOutreach() {
	a.handle("GET "+projectGroup+"/badges", a.any(a.outreach))
}

func (a *API) outreach(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	out := outreachJSON{Badges: []community.ReadmeShield{}, Feeds: []community.ProjectFeed{}}
	// Se pregunta como anónimo: es quien pinta la imagen de un README o lee el feed sin token.
	if a.d.Authz.Can(r.Context(), authz.Anonymous(), authz.ProjectRead, authz.ProjectRes(p)) {
		base := strings.TrimRight(a.d.BaseURL, "/") + "/" + org.Slug + "/" + p.Slug
		out.Public = true
		out.Badges = community.ReadmeShields(base, p.Name, !p.IssuesOff)
		out.Feeds = community.ProjectFeeds(base, !p.IssuesOff, p.DiscussionsOn, !secciones.Off(p, secciones.Wiki))
	}
	ok(w, out)
}
