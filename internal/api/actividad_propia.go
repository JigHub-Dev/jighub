package api

// La actividad de lo que sigue y observa la cuenta del token: lo mismo que la página Actividad.
//
//	GET /api/v1/user/activity?source=followed|watched&who=&kind=person|agent&type=release

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

// followedDays es la ventana hacia atrás, la de la página Actividad.
const followedDays = 60

type followedItemJSON struct {
	Type        string    `json:"type"` // work | new_project | star | stars | fact | announcement | release
	At          time.Time `json:"at"`
	Project     string    `json:"project"`
	Via         string    `json:"via"` // followed | watched | both
	Task        string    `json:"task,omitempty"`
	Motive      string    `json:"motive,omitempty"`
	Changes     int       `json:"changes,omitempty"`
	Reverted    int       `json:"reverted,omitempty"`
	Agents      []string  `json:"agents,omitempty"`
	Change      int64     `json:"change,omitempty"` // el último @N de la tarea
	Topic       string    `json:"topic,omitempty"`
	Title       string    `json:"title,omitempty"`
	Number      int       `json:"number,omitempty"` // la discusión del anuncio
	Tag         string    `json:"tag,omitempty"`    // la versión publicada
	Prerelease  bool      `json:"prerelease,omitempty"`
	Actor       string    `json:"actor,omitempty"`
	Responsible string    `json:"responsible,omitempty"`
	Stars       int       `json:"stars,omitempty"`
	URL         string    `json:"url"`
}

var (
	followedSources = map[string]string{"": community.FeedAll, "followed": community.FeedFollowed, "watched": community.FeedWatched}
	followedKinds   = map[string]string{"": "", "person": community.AuthorPerson, "agent": community.AuthorAgent}
	followedTypes   = map[string]string{community.ItemWork: "work", community.ItemProject: "new_project", community.ItemStarred: "star",
		community.ItemStars: "stars", community.ItemFact: "fact", community.ItemAnnounce: "announcement", community.ItemRelease: "release"}
	followedOnly = map[string]string{"": "", "work": community.ItemWork, "new_project": community.ItemProject, "star": community.ItemStarred,
		"fact": community.ItemFact, "announcement": community.ItemAnnounce, "release": community.ItemRelease}
	followedVia = map[string]string{community.FeedFollowed: "followed", community.FeedWatched: "watched", "ambos": "both"}
)

func (a *API) registerFollowedActivity() {
	a.handle("GET /api/v1/user/activity", a.need(a.followedActivity))
}

func (a *API) followedActivity(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	com, good := a.community(w)
	if !good {
		return
	}
	u, good := a.self(w, r, c, authz.UserRead)
	if !good {
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	q := r.URL.Query()
	source, knownSource := followedSources[q.Get("source")]
	kind, knownKind := followedKinds[q.Get("kind")]
	if !knownSource {
		failChoice(w, http.StatusBadRequest, "invalid_request", "source", namedKeys(followedSources))
		return
	}
	if !knownKind {
		failChoice(w, http.StatusBadRequest, "invalid_request", "kind", namedKeys(followedKinds))
		return
	}
	only, knownType := followedOnly[q.Get("type")]
	if !knownType {
		failChoice(w, http.StatusBadRequest, "invalid_request", "type", namedKeys(followedOnly))
		return
	}
	var before time.Time
	if cursor != "" {
		us, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || us <= 0 {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
			return
		}
		before = time.UnixMicro(us)
	}
	visible, err := a.d.Authz.VisibleProjects(ctx, c.actor)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	member := func(p store.Project) bool { return a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p)) }
	sc, err := com.FollowScope(ctx, c.actor, u.ID, visible, member, followedDays)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	in := sc.In
	in.Source, in.Kind, in.Only, in.Before, in.Limit = source, kind, only, before, limit
	in.Who = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(q.Get("who")), "@"))
	items, next, err := com.Feed(ctx, in)
	if err != nil {
		a.failCommunity(w, err)
		return
	}

	projects := make(map[uuid.UUID]store.Project, len(visible))
	for _, p := range visible {
		projects[p.ID] = p
	}
	orgs := map[uuid.UUID]string{}
	handles := map[uuid.UUID]string{}
	handle := func(id uuid.UUID) string {
		if id == uuid.Nil {
			return ""
		}
		h, known := handles[id]
		if !known {
			if who, err := a.d.Q.GetUser(ctx, id); err == nil {
				h = who.Handle
			}
			handles[id] = h
		}
		return h
	}
	pg := Page[followedItemJSON]{Data: []followedItemJSON{}}
	for _, it := range items {
		p := projects[it.ProjectID]
		slug, known := orgs[p.OrgID]
		if !known {
			org, err := a.d.Q.GetOrg(ctx, p.OrgID)
			if err != nil {
				fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
				return
			}
			slug = org.Slug
			orgs[p.OrgID] = slug
		}
		name := slug + "/" + p.Slug
		out := followedItemJSON{Type: followedTypes[it.Kind], At: it.At, Project: name, Via: followedVia[it.Via], Topic: it.Topic, URL: a.webURL("/" + name)}
		switch it.Kind {
		case community.ItemWork:
			out.Task, out.Motive, out.Changes, out.Reverted, out.Agents, out.Change = it.Task, it.Motive, it.Lands, it.Reverted, it.Agents, it.LastTx
			out.URL = a.webURL("/" + name + "/cambio/" + strconv.FormatInt(it.LastTx, 10))
		case community.ItemAnnounce:
			out.Title, out.Number = it.Title, it.Number
			out.URL = a.webURL("/" + name + "/discusiones/" + strconv.Itoa(it.Number))
		case community.ItemRelease:
			out.Title, out.Tag, out.Prerelease, out.Actor = it.Title, it.Tag, it.Prerelease, handle(it.ActorID)
			out.URL = a.webURL("/" + name + "/versiones/" + it.Tag)
		case community.ItemFact:
			out.Title, out.Actor, out.Responsible = it.Title, handle(it.ActorID), handle(it.ResponsibleID)
		case community.ItemStarred, community.ItemProject: // en un proyecto nuevo, quién lo creó si llega por seguir a esa cuenta
			out.Actor = it.Who
		case community.ItemStars:
			out.Stars = it.Stars
		}
		pg.Data = append(pg.Data, out)
	}
	if !next.IsZero() {
		cur := encodeCursor(strconv.FormatInt(next.UnixMicro(), 10))
		pg.NextCursor = &cur
		setNextLink(w, r, cur)
	}
	ok(w, pg)
}
