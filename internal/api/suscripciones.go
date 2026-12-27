package api

// «Mis suscripciones» por la API (docs/diseno/mis-suscripciones.md). Solo las filas de quien llama y solo de proyectos que el
// token puede leer: de lo demás no sale nada. Para quitar una están las rutas de cada issue y cada discusión; para los proyectos, `…/watch`.

import (
	"cmp"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/secciones"
	"jighub/internal/store"
)

type subscriptionItemJSON struct {
	Project   string    `json:"project"` // organización/proyecto
	Kind      string    `json:"kind"`    // issue | proposal | discussion
	Number    string    `json:"number"`
	Title     string    `json:"title,omitempty"` // ausente si la sección está apagada
	URL       string    `json:"url,omitempty"`
	State     string    `json:"state"`  // subscribed | muted (o más estricto: muted_…)
	Reason    string    `json:"reason"` // manual | author | comment | assigned | mention
	UpdatedAt time.Time `json:"updated_at"`
}

func (a *API) mySubscriptions(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserRead, "user", c.actor.Handle)
		return
	}
	cs := a.iss.Conv
	if cs == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return
	}
	q := r.URL.Query()
	f := conv.MySubscriptionsFilter{State: q.Get("state"), Reason: q.Get("reason")}
	if f.State != "" && f.State != conv.SubSubscribed && f.State != conv.SubMuted {
		failChoice(w, http.StatusBadRequest, "invalid_request", "state", []string{conv.SubSubscribed, conv.SubMuted})
		return
	}
	reasons := []string{conv.ReasonManual, conv.ReasonAuthor, conv.ReasonComment, conv.ReasonAssigned, conv.ReasonMention}
	if f.Reason != "" && !slices.Contains(reasons, f.Reason) {
		failChoice(w, http.StatusBadRequest, "invalid_request", "reason", reasons)
		return
	}
	failRead := func() {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las suscripciones.")
	}

	counts, err := cs.MySubscriptionProjects(ctx, c.actor.ID)
	if err != nil {
		failRead()
		return
	}
	ids := make([]uuid.UUID, 0, len(counts))
	for id := range counts {
		ids = append(ids, id)
	}
	visible, err := a.d.Authz.VisibleAmong(ctx, c.actor, ids)
	if err != nil {
		failRead()
		return
	}
	slugs, err := a.d.Q.ListOrgSlugsOfProjects(ctx, ids)
	if err != nil {
		failRead()
		return
	}
	orgs := make(map[uuid.UUID]string, len(slugs))
	for _, o := range slugs {
		orgs[o.ID] = o.OrgSlug
	}
	projects, names := map[uuid.UUID]store.Project{}, map[uuid.UUID]string{}
	want := strings.TrimSpace(q.Get("project"))
	for _, p := range visible {
		name := orgs[p.ID] + "/" + p.Slug
		// Ver el proyecto no basta: el token tiene que alcanzar a leerlo.
		if (want != "" && want != name) || !a.can(ctx, c, authz.ProjectRead, p) {
			continue
		}
		projects[p.ID], names[p.ID] = p, name
		f.Projects = append(f.Projects, p.ID)
		if a.discussionModerator(ctx, c, p) {
			f.Moderates = append(f.Moderates, p.ID)
		}
	}

	rows, _, err := cs.MySubscriptions(ctx, c.actor.ID, f, conv.MySubsPageSize*conv.MySubsMaxPage, 0)
	if err != nil {
		failRead()
		return
	}
	pg, good := paginate(w, r, rows, func(m conv.MySubscription) string { return m.Project.String() + "/" + m.Kind + "/" + m.Key }, seqKey)
	if !good {
		return
	}
	base := strings.TrimRight(a.d.BaseURL, "/")
	out := Page[subscriptionItemJSON]{Data: make([]subscriptionItemJSON, 0, len(pg.Data)), NextCursor: pg.NextCursor}
	refs := make([]conv.SubRef, len(pg.Data))
	for i, m := range pg.Data {
		refs[i] = conv.SubRef{Project: m.Project, Kind: m.Kind, Key: m.Key}
	}
	titles := cs.SubjectTitles(ctx, refs)
	for i, m := range pg.Data {
		path, title := "", titles[refs[i]]
		if k, known := cs.KindOf(m.Kind); known {
			path = k.Path(m.Key)
		}
		j := subscriptionItemJSON{Project: names[m.Project], Kind: m.Kind, Number: m.Key, Title: title, State: m.State, Reason: m.Reason, UpdatedAt: m.UpdatedAt}
		if m.Kind == "issue" && secciones.Off(projects[m.Project], secciones.Issues) ||
			m.Kind == "discussion" && secciones.Off(projects[m.Project], secciones.Discussions) {
			j.Title = ""
		} else if path != "" {
			j.URL = base + "/" + names[m.Project] + path
		}
		out.Data = append(out.Data, j)
	}
	ok(w, out)
}

type watchedProjectJSON struct {
	Project   string    `json:"project"` // organización/proyecto
	Level     string    `json:"level"`   // todo | excepciones | silencio
	URL       string    `json:"url"`
	UpdatedAt time.Time `json:"updated_at"`
}

// myWatchedProjects son los proyectos que quien llama observa y que el token puede leer, por nombre.
func (a *API) myWatchedProjects(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	com, good := a.community(w)
	if !good {
		return
	}
	u, good := a.self(w, r, c, authz.UserRead)
	if !good {
		return
	}
	level := r.URL.Query().Get("level")
	if level != "" && level != community.WatchAll && level != community.WatchExceptions && level != community.WatchNone {
		failChoice(w, http.StatusBadRequest, "invalid_request", "level", []string{community.WatchAll, community.WatchExceptions, community.WatchNone})
		return
	}
	failRead := func() {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las suscripciones.")
	}
	list, err := com.MyWatches(ctx, u.ID)
	if err != nil {
		failRead()
		return
	}
	ids := make([]uuid.UUID, len(list))
	watched := make(map[uuid.UUID]community.Watched, len(list))
	for i, x := range list {
		ids[i], watched[x.Project] = x.Project, x
	}
	visible, err := a.d.Authz.VisibleAmong(ctx, c.actor, ids)
	if err != nil {
		failRead()
		return
	}
	slugs, err := a.d.Q.ListOrgSlugsOfProjects(ctx, ids)
	if err != nil {
		failRead()
		return
	}
	orgs := make(map[uuid.UUID]string, len(slugs))
	for _, o := range slugs {
		orgs[o.ID] = o.OrgSlug
	}
	base := strings.TrimRight(a.d.BaseURL, "/")
	rows := make([]watchedProjectJSON, 0, len(visible))
	for _, p := range visible {
		x := watched[p.ID]
		// Ver el proyecto no basta: el token tiene que alcanzar a leerlo.
		if (level != "" && x.Level != level) || !a.can(ctx, c, authz.ProjectRead, p) {
			continue
		}
		name := orgs[p.ID] + "/" + p.Slug
		rows = append(rows, watchedProjectJSON{Project: name, Level: x.Level, URL: base + "/" + name, UpdatedAt: x.UpdatedAt})
	}
	slices.SortFunc(rows, func(x, y watchedProjectJSON) int { return cmp.Compare(x.Project, y.Project) })
	pg, good := paginate(w, r, rows, func(x watchedProjectJSON) string { return x.Project }, seqKey)
	if !good {
		return
	}
	ok(w, pg)
}
