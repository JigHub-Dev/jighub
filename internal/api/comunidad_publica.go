package api

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// API de comunidad (docs/API.md, «Comunidad»): destacar, observar, seguir, perfiles públicos, Explorar y temas. Las reglas
// son las de la web (`internal/community`). Lo que escribe pide `user.community`; destacar pasa además por la puerta de
// moderación del proyecto (comunidad.go). Observar es solo de personas; un agente consume eventos.
//
//	GET         /api/v1/user/stars                              lo que destacaste (`q` busca entre ellos)
//	PUT|DELETE  /api/v1/projects/{org}/{project}/star           destacar y quitar
//	GET|PUT|DELETE /api/v1/projects/{org}/{project}/watch       observar (nivel)
//	GET         /api/v1/users/{user}                            perfil público
//	PUT|DELETE  /api/v1/users/{user}/follow                     seguir a una cuenta
//	GET         /api/v1/users/{user}/followers|following        quién la sigue y a quién sigue (seguidores.go)
//	GET         /api/v1/users/{user}/work                       qué ha hecho en lo que puedes leer (trabajo_de_cuenta.go)
//	GET         /api/v1/users/{user}/contributions              el año por semanas y en qué proyectos (perfil_actividad.go)
//	GET         /api/v1/orgs/{org}/profile                      perfil público de una organización
//	PUT|DELETE  /api/v1/orgs/{org}/follow                       seguir a una organización
//	GET         /api/v1/explore                                 Explorar, con los parámetros de la web
//	GET         /api/v1/topics                                  temas

// topicsMax acota la lista de temas.
const topicsMax = 500

// starsMax acota los destacados que se listan.
const starsMax = 1000

func (a *API) registerCommunity() {
	p := "/api/v1/projects/{org}/{project}"
	a.handle("GET /api/v1/user/stars", a.need(a.starList))
	a.handle("PUT "+p+"/star", a.need(a.starPut))
	a.handle("DELETE "+p+"/star", a.need(a.starDelete))
	a.handle("GET "+p+"/watch", a.need(a.watchGet))
	a.handle("PUT "+p+"/watch", a.need(a.watchPut))
	a.handle("DELETE "+p+"/watch", a.need(a.watchDelete))
	a.handle("GET /api/v1/users/{user}", a.any(a.userProfile))
	a.handle("PUT /api/v1/users/{user}/follow", a.need(a.followUser(true)))
	a.handle("DELETE /api/v1/users/{user}/follow", a.need(a.followUser(false)))
	a.registerFollowLists()                                                        // seguidores.go
	a.registerPublicLists()                                                        // listas_ajenas.go
	a.handle("GET /api/v1/users/{user}/work", a.any(a.userWork))                   // trabajo_de_cuenta.go
	a.handle("GET /api/v1/users/{user}/contributions", a.any(a.userContributions)) // perfil_actividad.go
	a.handle("GET /api/v1/orgs/{org}/profile", a.any(a.orgPublicProfile))
	a.handle("GET /api/v1/orgs/{org}/membership", a.need(a.orgListingGet))
	a.handle("PUT /api/v1/orgs/{org}/membership", a.need(a.orgListingPut))
	a.registerOrgOnProfile() // org_en_perfil.go
	a.handle("PUT /api/v1/orgs/{org}/follow", a.need(a.followOrg(true)))
	a.handle("DELETE /api/v1/orgs/{org}/follow", a.need(a.followOrg(false)))
	a.handle("GET /api/v1/explore", a.any(a.exploreProjects))
	a.handle("GET /api/v1/explore/for-you", a.need(a.forYou)) // para_ti.go
	a.handle("GET /api/v1/topics", a.any(a.topicList))
}

// ---- formas ----

type starJSON struct {
	Project string `json:"project"` // org/proyecto
	Starred bool   `json:"starred"`
	Stars   int    `json:"stars"`
	// Al quitar la estrella, las listas propias de donde salió el proyecto.
	RemovedFromLists []string `json:"removed_from_lists,omitempty"`
}

type watchJSON struct {
	Project  string `json:"project"`
	Watching bool   `json:"watching"`
	Level    string `json:"level,omitempty"` // todo | excepciones | silencio
}

type watchIn struct {
	Level string `json:"level"`
}

type followJSON struct {
	Kind      string `json:"kind"` // person | agent | org
	Handle    string `json:"handle"`
	Following bool   `json:"following"`
	Followers int    `json:"followers"`
	// Announcements: de una organización que sigues, si te avisan de sus anuncios.
	Announcements *bool `json:"announcements,omitempty"`
}

type profileStatsJSON struct {
	Lands    int  `json:"lands"`
	Kept     int  `json:"kept"` // los que siguen en el tronco
	Reverted int  `json:"reverted"`
	Projects int  `json:"projects"`
	GreenPct *int `json:"green_pct"` // null: todavía no hay ninguno verificado
	Merged   int  `json:"merged_proposals"`
}

type profileJSON struct {
	Handle         string           `json:"handle"`
	DisplayName    string           `json:"display_name"`
	Kind           string           `json:"kind"`
	Bio            string           `json:"bio,omitempty"`
	AvatarURL      string           `json:"avatar_url,omitempty"`
	CreatedAt      time.Time        `json:"created_at"`
	Responsible    *respJSON        `json:"responsible,omitempty"`
	DeclaredModel  string           `json:"declared_model,omitempty"` // agentes: el modelo que declara su responsable
	Followers      int              `json:"followers"`
	FollowingCount int              `json:"following_count"`
	Following      *bool            `json:"following,omitempty"`   // solo con token: si tú la sigues
	FollowsYou     *bool            `json:"follows_you,omitempty"` // solo con token, y no en tu propio perfil
	Stats          profileStatsJSON `json:"stats"`
	URL            string           `json:"url"`
	// Lo demás que enseña la página (perfil_publico.go).
	Status        *ownStatusJSON     `json:"status,omitempty"`
	Links         []ownLinkJSON      `json:"links"`
	Pins          []string           `json:"pins"` // organización/proyecto
	Readme        string             `json:"readme,omitempty"`
	ReadmeProject string             `json:"readme_project,omitempty"`
	Agents        []accountRefJSON   `json:"agents"` // de una persona: los que publicó
	Organizations []accountOrgJSON   `json:"organizations"`
	Badges        []accountBadgeJSON `json:"badges"`
	// RecognizedHelp es la ayuda sin commits que le anotaron en proyectos que puedes leer (reconocidas.go).
	RecognizedHelp []accountCreditJSON `json:"recognized_help"`
}

type orgProfileJSON struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Followers   int    `json:"followers"`
	Following   *bool  `json:"following,omitempty"` // solo con token
	// AnnouncementNotices: si pediste el aviso de sus anuncios. Solo con token.
	AnnouncementNotices *bool `json:"announcement_notices,omitempty"`
	Projects            int   `json:"projects"` // los que puedes leer
	// Languages: los que más se repiten en los proyectos que puedes leer.
	Languages []string `json:"languages,omitempty"`
	// HelpWanted son sus proyectos públicos con tareas para empezar libres.
	HelpWanted []helpWantedJSON `json:"help_wanted,omitempty"`
	URL        string           `json:"url"`
	// DiscussionsProject es el proyecto del que salen sus discusiones, si puedes leerlo.
	DiscussionsProject string `json:"discussions_project,omitempty"`
	// Qué hace y quién está (org_pagina.go). Con un proyecto `perfil`, readme va vacío y readme_project dice de dónde sale.
	Website        string           `json:"website,omitempty"`
	VerifiedDomain string           `json:"verified_domain,omitempty"`
	Links          []ownLinkJSON    `json:"links"`
	Pins           []string         `json:"pins"` // organización/proyecto
	Readme         string           `json:"readme,omitempty"`
	ReadmeProject  string           `json:"readme_project,omitempty"`
	People         []orgPersonJSON  `json:"people"`
	Releases       []orgReleaseJSON `json:"releases"`
	MemberReadme   string           `json:"member_readme,omitempty"`
	ImageURL       string           `json:"image_url,omitempty"` // org_imagen.go
	Location       string           `json:"location,omitempty"`
	ContactEmail   string           `json:"contact_email,omitempty"` // el que un dueño publicó en la página
}

type exploreProjectJSON struct {
	Org         string     `json:"org"`
	Project     string     `json:"project"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Topics      []string   `json:"topics"`
	Stars       int        `json:"stars"`
	Watchers    int        `json:"watchers"`
	Forks       int        `json:"forks"`
	Agents24h   int        `json:"agents_24h"`
	Health      float64    `json:"health"` // 0 a 1
	Green       *bool      `json:"green"`  // última corrida del verificador; null: ninguna
	LastGreenAt *time.Time `json:"last_green_at,omitempty"`
	URL         string     `json:"url"`
	// Week solo viene con orden=semana: por qué el proyecto sale esta semana.
	Week *community.Week `json:"week,omitempty"`
	// HelpWanted: tareas para empezar libres. Si viene, el proyecto busca ayuda (busca_ayuda.go).
	HelpWanted int `json:"help_wanted,omitempty"`
	// Reasons solo viene en «Para ti»: por qué se le sugiere a quien pregunta (para_ti.go).
	Reasons []string `json:"reasons,omitempty"`
}

type topicJSON struct {
	Topic         string `json:"topic"`
	Projects      int    `json:"projects"`
	Organizations int    `json:"organizations"`
	Moving        int    `json:"moving"` // proyectos del tema con cambios en verde esta semana
}

// ---- común ----

func (a *API) community(w http.ResponseWriter) (*community.Service, bool) {
	if a.com.Com == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La capa de comunidad no está disponible.")
		return nil, false
	}
	return a.com.Com, true
}

func (a *API) failCommunity(w http.ResponseWriter, err error) {
	switch code := community.GateCode(err); {
	case code != "":
		fail(w, http.StatusForbidden, code, err.Error())
	case errors.Is(err, community.ErrBlocked):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case accounts.KindOf(err) == accounts.KindRate:
		tope.SetRetryAfter(w.Header(), tope.RetryIn(err))
		fail(w, http.StatusTooManyRequests, "rate_limited", err.Error())
	case community.IsUser(err):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
	default:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

// self comprueba con Can() que quien llama puede hacer act sobre su propia cuenta y la lee.
func (a *API) self(w http.ResponseWriter, r *http.Request, c caller, act authz.Action) (store.User, bool) {
	if !a.d.Authz.Can(r.Context(), c.actor, act, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, act, "user", c.actor.Handle)
		return store.User{}, false
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return store.User{}, false
	}
	return u, true
}

// viewer es la cuenta que mira en una lectura pública: nil sin token o con un token sin `user.read`.
func (a *API) viewer(ctx context.Context, c caller) *store.User {
	if c.actor.IsAnonymous() || !a.d.Authz.Can(ctx, c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		return nil
	}
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		return nil
	}
	return &u
}

func (a *API) webURL(path string) string { return strings.TrimRight(a.d.BaseURL, "/") + path }

// ---- destacar ----

func (a *API) starList(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	u, good := a.self(w, r, c, authz.UserRead)
	if !good {
		return
	}
	ids, err := a.d.Q.ListStarredProjectIDs(ctx, store.ListStarredProjectIDsParams{UserID: u.ID, Limit: starsMax})
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los destacados.")
		return
	}
	visible, err := a.d.Authz.VisibleProjects(ctx, c.actor)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	byID := map[uuid.UUID]store.Project{}
	for _, p := range visible {
		byID[p.ID] = p
	}
	if q := r.URL.Query().Get("q"); q != "" {
		com, good := a.community(w)
		if !good {
			return
		}
		if ids, err = com.SearchAmong(ctx, ids, q); err != nil {
			a.failCommunity(w, err)
			return
		}
	}
	orgs := map[uuid.UUID]store.Organization{}
	out := []projectJSON{}
	for _, id := range ids {
		p, found := byID[id]
		if !found {
			continue
		}
		org, known := orgs[p.OrgID]
		if !known {
			if org, err = a.d.Q.GetOrg(ctx, p.OrgID); err != nil {
				continue
			}
			orgs[p.OrgID] = org
		}
		out = append(out, a.projectView(ctx, c, org, p, false))
	}
	if pg, good := paginate(w, r, out, func(p projectJSON) string { return p.Org + "/" + p.Slug }, seqKey); good {
		ok(w, pg)
	}
}

func (a *API) starState(w http.ResponseWriter, r *http.Request, org store.Organization, p store.Project, starred bool, removed ...string) {
	n, err := a.d.Q.CountStars(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron contar las estrellas.")
		return
	}
	ok(w, starJSON{Project: org.Slug + "/" + p.Slug, Starred: starred, Stars: int(n), RemovedFromLists: removed})
}

func (a *API) starPut(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	u, good := a.self(w, r, c, authz.UserCommunity)
	if !good {
		return
	}
	r, good = a.gateWrite(w, r, c, p, community.ActStar)
	if !good {
		return
	}
	if err := com.Star(r.Context(), u, p); err != nil {
		a.failCommunity(w, err)
		return
	}
	a.starState(w, r, org, p, true)
}

// Quitar la estrella propia nunca se frena (como quitar una reacción).
func (a *API) starDelete(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	u, good := a.self(w, r, c, authz.UserCommunity)
	if !good {
		return
	}
	org, p, seen, good := a.retireTarget(w, r, c, com, community.TieStar)
	if !good {
		return
	}
	removed, err := com.Unstar(r.Context(), u, p)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	if !seen {
		ok(w, starJSON{Project: org.Slug + "/" + p.Slug, RemovedFromLists: removed})
		return
	}
	a.starState(w, r, org, p, false, removed...)
}

// ---- observar ----

func (a *API) watchState(w http.ResponseWriter, r *http.Request, org store.Organization, p store.Project, u store.User) {
	level, err := a.com.Com.WatchLevel(r.Context(), u.ID, p.ID)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	ok(w, watchJSON{Project: org.Slug + "/" + p.Slug, Watching: level != community.WatchOff, Level: level})
}

func (a *API) watchGet(w http.ResponseWriter, r *http.Request, c caller) {
	if _, good := a.community(w); !good {
		return
	}
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	u, good := a.self(w, r, c, authz.UserRead)
	if !good {
		return
	}
	a.watchState(w, r, org, p, u)
}

// setWatch resuelve y aplica un nivel de observación. Observar es de personas, como en la web.
func (a *API) setWatch(w http.ResponseWriter, r *http.Request, c caller, level string) {
	com, good := a.community(w)
	if !good {
		return
	}
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	u, good := a.self(w, r, c, authz.UserCommunity)
	if !good {
		return
	}
	if u.Kind == "agent" {
		fail(w, http.StatusForbidden, "forbidden", "Observar es de personas: un agente consume eventos por la API.")
		return
	}
	if err := com.Watch(r.Context(), u, p, level); err != nil {
		a.failCommunity(w, err)
		return
	}
	a.watchState(w, r, org, p, u)
}

func (a *API) watchPut(w http.ResponseWriter, r *http.Request, c caller) {
	var in watchIn
	if !readStrict(w, r, &in) {
		return
	}
	switch in.Level {
	case community.WatchAll, community.WatchExceptions, community.WatchNone:
		a.setWatch(w, r, c, in.Level)
	default:
		failChoice(w, http.StatusUnprocessableEntity, "invalid", "level", []string{community.WatchAll, community.WatchExceptions, community.WatchNone})
	}
}

// Dejar de observar es retirar lo propio: vale aunque el proyecto ya no se pueda leer.
func (a *API) watchDelete(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	u, good := a.self(w, r, c, authz.UserCommunity)
	if !good {
		return
	}
	org, p, seen, good := a.retireTarget(w, r, c, com, community.TieWatch)
	if !good {
		return
	}
	if u.Kind == "agent" {
		fail(w, http.StatusForbidden, "forbidden", "Observar es de personas: un agente consume eventos por la API.")
		return
	}
	if err := com.Watch(r.Context(), u, p, community.WatchOff); err != nil {
		a.failCommunity(w, err)
		return
	}
	if !seen {
		ok(w, watchJSON{Project: org.Slug + "/" + p.Slug})
		return
	}
	a.watchState(w, r, org, p, u)
}

// ---- seguir y perfiles ----

// profileTarget es la cuenta de la ruta si actor ve su perfil, o si viene a retirar su propio vínculo tie (seen falso); si
// no, el 404 de una cuenta que no existe (community.AccountTarget).
func (a *API) profileTarget(w http.ResponseWriter, r *http.Request, com *community.Service, actor authz.Actor, tie community.Tie) (who store.User, seen, good bool) {
	who, seen, err := com.AccountTarget(r.Context(), actor, r.PathValue("user"), tie)
	switch {
	case errors.Is(err, community.ErrNotSeen):
		fail(w, http.StatusNotFound, "not_found", "No existe esa cuenta o su perfil no es público.")
	case err != nil:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
	default:
		return who, seen, true
	}
	return who, false, false
}

// orgTarget es profileTarget para la organización de la ruta.
func (a *API) orgTarget(w http.ResponseWriter, r *http.Request, com *community.Service, actor authz.Actor, tie community.Tie) (org store.Organization, seen, good bool) {
	org, seen, err := com.OrgTarget(r.Context(), actor, r.PathValue("org"), tie)
	switch {
	case errors.Is(err, community.ErrNotSeen):
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
	case err != nil:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la organización.")
	default:
		return org, seen, true
	}
	return org, false, false
}

// retireTarget es el proyecto de la ruta cuando quien llama viene a retirar lo suyo (su estrella o su observación): vale aunque
// ya no pueda leerlo (seen falso); sin vínculo, el 404 de un proyecto que no existe.
func (a *API) retireTarget(w http.ResponseWriter, r *http.Request, c caller, com *community.Service, tie community.Tie) (org store.Organization, p store.Project, seen, good bool) {
	org, p, seen, err := com.ProjectTarget(r.Context(), c.actor, r.PathValue("org"), r.PathValue("project"), tie)
	switch {
	case errors.Is(err, community.ErrNotSeen):
		fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
	case err != nil:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el proyecto.")
	default:
		return org, p, seen, true
	}
	return org, p, false, false
}

func (a *API) userProfile(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	com, good := a.community(w)
	if !good {
		return
	}
	viewer := a.viewer(ctx, c)
	actor := c.actor
	if viewer == nil { // sin `user.read` el perfil se mira como sin cuenta
		actor = authz.Anonymous()
	}
	who, _, good := a.profileTarget(w, r, com, actor, community.TieNone)
	if !good {
		return
	}
	visible, err := a.d.Authz.VisibleProjects(ctx, c.actor)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	ids := make([]uuid.UUID, len(visible))
	for i, p := range visible {
		ids[i] = p.ID
	}
	// Los lands de una persona suman los de sus agentes; los de un agente, solo los suyos (como en la web).
	fam := []store.User{who}
	if who.Kind != "agent" {
		if fam, err = com.Family(ctx, who.ID); err != nil {
			a.failCommunity(w, err)
			return
		}
	}
	st, err := com.Stats(ctx, com.JigNames(ctx, fam), ids)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	base := a.userView(ctx, who)
	out := profileJSON{Handle: who.Handle, DisplayName: who.DisplayName, Kind: who.Kind, Bio: who.Bio, AvatarURL: base.AvatarURL,
		CreatedAt: who.CreatedAt.Time, Responsible: base.Responsible, URL: a.webURL("/u/" + who.Handle),
		Stats: profileStatsJSON{Lands: st.Lands, Kept: st.Kept, Reverted: st.Reverted, Projects: st.Projects}}
	if who.Kind == "agent" {
		out.DeclaredModel = who.DeclaredModel
	}
	if pct, has := st.GreenPct(); has {
		out.Stats.GreenPct = &pct
	}
	users := make([]uuid.UUID, len(fam))
	for i, u := range fam {
		users[i] = u.ID
	}
	if out.Stats.Merged, err = com.MergedProposals(ctx, users, ids); err != nil {
		a.failCommunity(w, err)
		return
	}
	if n, err := a.d.Q.CountFollowersOfUser(ctx, &who.ID); err == nil {
		out.Followers = int(n)
	}
	if n, err := a.d.Q.CountFollowingOfUser(ctx, who.ID); err == nil {
		out.FollowingCount = int(n)
	}
	if viewer != nil {
		if f, err := a.d.Q.IsFollowingUser(ctx, store.IsFollowingUserParams{FollowerID: viewer.ID, FolloweeUserID: &who.ID}); err == nil {
			out.Following = &f
		}
		if viewer.ID != who.ID {
			if f, err := a.d.Q.IsFollowingUser(ctx, store.IsFollowingUserParams{FollowerID: who.ID, FolloweeUserID: &viewer.ID}); err == nil {
				out.FollowsYou = &f
			}
		}
	}
	if err := a.publicExtras(ctx, com, c, actor, viewer, who, fam, ids, &out); err != nil {
		a.failCommunity(w, err)
		return
	}
	out.RecognizedHelp = a.recognizedHelp(ctx, com, who, visible)
	ok(w, out)
}

func (a *API) followUser(follow bool) handler {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		ctx := r.Context()
		com, good := a.community(w)
		if !good {
			return
		}
		u, good := a.self(w, r, c, authz.UserCommunity)
		if !good {
			return
		}
		tie := community.TieNone
		if !follow {
			tie = community.TieFollow
		}
		who, seen, good := a.profileTarget(w, r, com, c.actor, tie)
		if !good {
			return
		}
		var err error
		if follow {
			err = com.FollowUser(ctx, u, who)
		} else {
			err = com.UnfollowUser(ctx, u.ID, who.ID)
		}
		if err != nil {
			a.failCommunity(w, err)
			return
		}
		out := followJSON{Kind: who.Kind, Handle: who.Handle, Following: follow}
		if seen { // de lo que ya no se ve no se cuenta nada
			n, err := a.d.Q.CountFollowersOfUser(ctx, &who.ID)
			if err != nil {
				a.failCommunity(w, err)
				return
			}
			out.Followers = int(n)
		}
		ok(w, out)
	}
}

func (a *API) orgPublicProfile(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	com, good := a.community(w)
	if !good {
		return
	}
	viewer := a.viewer(ctx, c)
	org, _, good := a.orgTarget(w, r, com, c.actor, community.TieNone)
	if !good {
		return
	}
	visible, err := a.d.Authz.VisibleProjects(ctx, c.actor)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	var mine []uuid.UUID
	for _, p := range visible {
		if p.OrgID == org.ID {
			mine = append(mine, p.ID)
		}
	}
	out := orgProfileJSON{Slug: org.Slug, Name: org.Name, Description: org.Description, Projects: len(mine), URL: a.webURL("/" + org.Slug)}
	if out.Languages, err = com.LanguagesAmong(ctx, mine); err != nil {
		a.failCommunity(w, err)
		return
	}
	if out.HelpWanted, err = a.orgHelpWanted(ctx, c, com, org, visible); err != nil {
		a.failCommunity(w, err)
		return
	}
	if err := a.orgPage(ctx, c, com, org, &out); err != nil {
		a.failCommunity(w, err)
		return
	}
	if p, on := accounts.OrgDiscussionsProject(ctx, a.d.Q, a.d.Authz, org, c.actor); on {
		out.DiscussionsProject = p.Slug
	}
	if f, err := a.d.Q.CountFollowersOfOrg(ctx, &org.ID); err == nil {
		out.Followers = int(f)
	}
	if viewer != nil {
		if f, err := a.d.Q.IsFollowingOrg(ctx, store.IsFollowingOrgParams{FollowerID: viewer.ID, FolloweeOrgID: &org.ID}); err == nil {
			out.Following = &f
		}
		if on, err := com.OrgAnnouncements(ctx, viewer.ID, org.ID); err == nil {
			out.AnnouncementNotices = &on
		}
	}
	ok(w, out)
}

func (a *API) followOrg(follow bool) handler {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		ctx := r.Context()
		com, good := a.community(w)
		if !good {
			return
		}
		u, good := a.self(w, r, c, authz.UserCommunity)
		if !good {
			return
		}
		// ?announcements= pide o quita el aviso de sus anuncios, que es de personas; sin él se queda como estaba.
		var notices *bool
		if follow {
			switch r.URL.Query().Get("announcements") {
			case "":
			case "true", "false":
				on := r.URL.Query().Get("announcements") == "true"
				if on && u.Kind != "person" {
					fail(w, http.StatusForbidden, "people_only", "Los avisos de anuncios son de personas: un agente sigue, pero no los pide.")
					return
				}
				notices = &on
			default:
				failChoice(w, http.StatusBadRequest, "invalid_request", "announcements", []string{"true", "false"})
				return
			}
		}
		tie := community.TieNone
		if !follow {
			tie = community.TieFollow
		}
		org, seen, good := a.orgTarget(w, r, com, c.actor, tie)
		if !good {
			return
		}
		var err error
		if follow {
			err = com.FollowOrg(ctx, u, org.ID)
		} else {
			err = com.UnfollowOrg(ctx, u.ID, org.ID)
		}
		if err != nil {
			a.failCommunity(w, err)
			return
		}
		out := followJSON{Kind: "org", Handle: org.Slug, Following: follow}
		if follow {
			if notices != nil {
				if err := com.SetOrgAnnouncements(ctx, u.ID, org.ID, *notices); err != nil {
					a.failCommunity(w, err)
					return
				}
			}
			on, err := com.OrgAnnouncements(ctx, u.ID, org.ID)
			if err != nil {
				a.failCommunity(w, err)
				return
			}
			out.Announcements = &on
		}
		if seen { // de lo que ya no se ve no se cuenta nada
			n, err := a.d.Q.CountFollowersOfOrg(ctx, &org.ID)
			if err != nil {
				a.failCommunity(w, err)
				return
			}
			out.Followers = int(n)
		}
		ok(w, out)
	}
}

// ---- explorar y temas ----

func (a *API) exploreProjects(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	// La web ignora lo que no reconoce en la dirección; aquí se dice.
	v := r.URL.Query()
	if !knownChoice(w, http.StatusUnprocessableEntity, "invalid", "orden", v.Get("orden"), community.ExploreSorts) ||
		!knownChoice(w, http.StatusUnprocessableEntity, "invalid", "trabajando", v.Get("trabajando"), []string{community.AgentsWith, community.AgentsWithout}) ||
		!knownChoice(w, http.StatusUnprocessableEntity, "invalid", "verde", v.Get("verde"), []string{"1"}) ||
		!knownChoice(w, http.StatusUnprocessableEntity, "invalid", "ayuda", v.Get("ayuda"), []string{"1"}) {
		return
	}
	query := community.ParseExploreQuery(v)
	query.Viewer = a.helpViewer(r.Context(), c)
	refs, err := com.ExploreRefs(r.Context(), query)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	// Se pagina antes de calcular: solo se arman las tarjetas de la página.
	pg, good := paginate(w, r, refs, func(p community.ExploreRef) string { return p.Org + "/" + p.Slug }, seqKey)
	if !good {
		return
	}
	cards, err := com.ListedCards(r.Context(), pg.Data)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	items := a.exploreItems(cards)
	if err := a.markHelpWanted(r.Context(), c, com, cards, items); err != nil {
		a.failCommunity(w, err)
		return
	}
	if query.Sort == community.SortWeek {
		ids := make([]uuid.UUID, len(cards))
		for i, cd := range cards {
			ids[i] = cd.Project.ID
		}
		week, err := com.WeekOf(r.Context(), ids)
		if err != nil {
			a.failCommunity(w, err)
			return
		}
		for i, id := range ids {
			if wk, has := week[id]; has {
				items[i].Week = &wk
			}
		}
	}
	ok(w, Page[exploreProjectJSON]{Data: items, NextCursor: pg.NextCursor})
}

// exploreItems es un proyecto de cada tarjeta, como los devuelven Explorar y las colecciones.
func (a *API) exploreItems(cards []community.Card) []exploreProjectJSON {
	out := make([]exploreProjectJSON, 0, len(cards))
	for _, cd := range cards {
		topics := append([]string{}, cd.Project.Topics...)
		sort.Strings(topics)
		out = append(out, exploreProjectJSON{Org: cd.OrgSlug, Project: cd.Project.Slug, Name: cd.Project.Name, Description: cd.Project.Description,
			Topics: topics, Stars: cd.Stars, Watchers: cd.Watchers, Forks: cd.Forks, Agents24h: cd.Agents24h, Health: cd.Health,
			Green: cd.LastRunOK, LastGreenAt: cd.LastOKAt, URL: a.webURL(cd.Base())})
	}
	return out
}

func (a *API) topicList(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	topics, err := com.TopicDirectory(r.Context(), topicsMax)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	out := make([]topicJSON, 0, len(topics))
	for _, t := range topics {
		out = append(out, topicJSON{Topic: t.Topic, Projects: t.Projects, Organizations: t.Organizations, Moving: t.Moving})
	}
	if pg, good := paginate(w, r, out, func(t topicJSON) string { return t.Topic }, seqKey); good {
		ok(w, pg)
	}
}
