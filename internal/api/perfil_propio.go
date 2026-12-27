package api

// El perfil público de la cuenta del token y sus listas de proyectos destacados, con las reglas de la web (web/perfil_completo.go
// y web/perfil_presentacion.go). Solo campos públicos: nada de correo, contraseña, passkeys, sesiones ni identidad. La
// visibilidad del perfil, el perfil público de un agente, la foto, el diseño y las listas de organizaciones siguen en la web.
//
//	GET|PATCH          /api/v1/user/profile
//	GET|POST           /api/v1/user/lists
//	GET|PATCH|DELETE   /api/v1/user/lists/{slug}

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

// profileHome es el proyecto de la organización propia cuyo README es la presentación (web: perfilProject).
const profileHome = "perfil"

type ownLinkJSON struct {
	Label string `json:"label"`
	URL   string `json:"url"`
}

type ownStatusJSON struct {
	Message      string     `json:"message"`
	Availability string     `json:"availability"` // disponible | ocupada | fuera | vacío
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
}

type ownStatusIn struct {
	Message      string `json:"message"`
	Availability string `json:"availability"`
	Expires      string `json:"expires,omitempty"` // nunca | hora | hoy | semana | AAAA-MM-DD
}

type ownProfileJSON struct {
	Handle            string        `json:"handle"`
	Kind              string        `json:"kind"`
	DisplayName       string        `json:"display_name"`
	Bio               string        `json:"bio"`
	Company           string        `json:"company"`
	Location          string        `json:"location"`
	Links             []ownLinkJSON `json:"links"`
	Status            ownStatusJSON `json:"status"`
	Pins              []string      `json:"pins"` // organización/proyecto
	Readme            string        `json:"readme"`
	ReadmeFromProject bool          `json:"readme_from_project"` // con proyecto `perfil`, el README sale de él
	Hidden            bool          `json:"hidden"`              // el perfil de una persona no sale para los demás
	URL               string        `json:"url"`
}

// ownProfileIn: lo que no se manda se queda. Un campo que no está aquí se rechaza, no se ignora.
type ownProfileIn struct {
	DisplayName *string        `json:"display_name,omitempty"`
	Bio         *string        `json:"bio,omitempty"`
	Company     *string        `json:"company,omitempty"`
	Location    *string        `json:"location,omitempty"`
	Links       *[]ownLinkJSON `json:"links,omitempty"` // reemplaza
	Status      *ownStatusIn   `json:"status,omitempty"`
	Pins        *[]string      `json:"pins,omitempty"` // reemplaza
	Readme      *string        `json:"readme,omitempty"`
	Hidden      *bool          `json:"hidden,omitempty"` // solo una persona
}

type ownListJSON struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Private     bool     `json:"private"`
	Projects    []string `json:"projects"` // los que puedes leer, en orden
	URL         string   `json:"url"`
}

type ownListsJSON struct {
	Data []ownListJSON `json:"data"`
}

type ownListIn struct {
	Name           *string  `json:"name,omitempty"`
	Description    *string  `json:"description,omitempty"`
	Private        *bool    `json:"private,omitempty"`
	AddProjects    []string `json:"add_projects,omitempty"` // solo proyectos que la cuenta destacó
	RemoveProjects []string `json:"remove_projects,omitempty"`
	MoveUp         string   `json:"move_up,omitempty"`   // organización/proyecto que sube un puesto; solo al cambiar
	MoveDown       string   `json:"move_down,omitempty"` // organización/proyecto que baja un puesto; solo al cambiar
}

func (a *API) registerOwnProfile() {
	a.handle("GET /api/v1/user/profile", a.need(a.ownProfileGet))
	a.handle("PATCH /api/v1/user/profile", a.need(a.ownProfilePatch))
	a.handle("GET /api/v1/user/lists", a.need(a.ownLists))
	a.handle("POST /api/v1/user/lists", a.need(a.ownListCreate))
	a.handle("GET /api/v1/user/lists/{slug}", a.need(a.ownListGet))
	a.handle("PATCH /api/v1/user/lists/{slug}", a.need(a.ownListPatch))
	a.handle("DELETE /api/v1/user/lists/{slug}", a.need(a.ownListDelete))
}

func strictJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	return readBody(w, r, v, bodyRules{max: 128 << 10, strict: true})
}

func invalidProfile(w http.ResponseWriter, msg string) {
	fail(w, http.StatusUnprocessableEntity, "invalid", msg)
}

// ownProfile resuelve la cuenta propia y la capa de comunidad.
func (a *API) ownProfile(w http.ResponseWriter, r *http.Request, c caller, act authz.Action) (*community.Service, store.User, bool) {
	com, good := a.community(w)
	if !good {
		return nil, store.User{}, false
	}
	u, good := a.self(w, r, c, act)
	return com, u, good
}

// projectNames son los proyectos que quien llama puede leer, por id, como «organización/proyecto».
func (a *API) projectNames(ctx context.Context, actor authz.Actor) (map[uuid.UUID]string, error) {
	ps, err := a.d.Authz.VisibleProjects(ctx, actor)
	if err != nil {
		return nil, err
	}
	orgs := map[uuid.UUID]string{}
	out := make(map[uuid.UUID]string, len(ps))
	for _, p := range ps {
		slug, seen := orgs[p.OrgID]
		if !seen {
			o, err := a.d.Q.GetOrg(ctx, p.OrgID)
			if err != nil {
				return nil, err
			}
			slug, orgs[p.OrgID] = o.Slug, o.Slug
		}
		out[p.ID] = slug + "/" + p.Slug
	}
	return out, nil
}

func named(ids []uuid.UUID, names map[uuid.UUID]string) []string {
	out := []string{}
	for _, id := range ids {
		if n, seen := names[id]; seen {
			out = append(out, n)
		}
	}
	return out
}

// readableRefs convierte «organización/proyecto» en ids, solo entre lo que quien llama lee.
func (a *API) readableRefs(w http.ResponseWriter, r *http.Request, c caller, refs []string) ([]uuid.UUID, bool) {
	if len(refs) == 0 {
		return nil, true
	}
	names, err := a.projectNames(r.Context(), c.actor)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return nil, false
	}
	var out []uuid.UUID
	for _, ref := range refs {
		found := uuid.Nil
		for id, n := range names {
			if strings.EqualFold(n, strings.TrimSpace(ref)) {
				found = id
			}
		}
		if found == uuid.Nil {
			invalidProfile(w, "No existe el proyecto "+ref+" o no puedes verlo.")
			return nil, false
		}
		out = append(out, found)
	}
	return out, true
}

// readmeFromProject dice si la presentación sale del proyecto `perfil` de la organización propia.
func (a *API) readmeFromProject(ctx context.Context, u store.User) (bool, error) {
	org, err := a.d.Q.GetOrgBySlug(ctx, u.Handle)
	if err == nil {
		_, err = a.d.Q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: org.ID, UserID: u.ID})
	}
	if err == nil {
		_, err = a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: profileHome})
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// pinnable son los proyectos que la web ofrece fijar: públicos, de sus organizaciones (las de su responsable, si es un agente),
// donde entraron cambios suyos, o ya fijados.
func (a *API) pinnable(ctx context.Context, com *community.Service, u store.User) (map[uuid.UUID]bool, error) {
	pub, err := a.d.Authz.VisibleProjects(ctx, authz.Anonymous())
	if err != nil {
		return nil, err
	}
	member := u.ID
	orgs := map[uuid.UUID]bool{}
	if u.Kind == "agent" {
		switch {
		case u.ResponsibleUserID != nil:
			member = *u.ResponsibleUserID
		case u.ResponsibleOrgID != nil:
			orgs[*u.ResponsibleOrgID] = true
		}
	}
	ms, err := a.d.Q.ListOrgsForUser(ctx, member)
	if err != nil {
		return nil, err
	}
	for _, m := range ms {
		orgs[m.ID] = true
	}
	current, err := com.PinsRaw(ctx, community.UserOwner(u.ID))
	if err != nil {
		return nil, err
	}
	ids := make([]uuid.UUID, len(pub))
	for i, p := range pub {
		ids[i] = p.ID
	}
	handles := []string{strings.ToLower(u.Handle)}
	if u.Kind != "agent" {
		fam, err := com.Family(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		handles = com.JigNames(ctx, fam)
	}
	use, err := com.Projects(ctx, handles, ids, 100)
	if err != nil {
		return nil, err
	}
	want := map[uuid.UUID]bool{}
	for _, x := range use {
		want[x.ProjectID] = true
	}
	for _, p := range pub {
		if orgs[p.OrgID] || slices.Contains(current, p.ID) {
			want[p.ID] = true
		}
	}
	return want, nil
}

func (a *API) ownProfileBody(w http.ResponseWriter, r *http.Request, c caller, com *community.Service, u store.User) {
	ctx := r.Context()
	out := ownProfileJSON{Handle: u.Handle, Kind: u.Kind, DisplayName: u.DisplayName, Bio: u.Bio, Company: u.Company, Location: u.Location,
		Readme: u.ProfileReadme, Hidden: u.ProfileHidden, Links: []ownLinkJSON{}, URL: a.webURL("/u/" + u.Handle)}
	st, err := com.StatusOf(ctx, u.ID)
	var links []community.Link
	var pins []uuid.UUID
	var names map[uuid.UUID]string
	if err == nil {
		links, err = com.LinksOf(ctx, u.ID)
	}
	if err == nil {
		pins, err = com.PinsRaw(ctx, community.UserOwner(u.ID))
	}
	if err == nil {
		names, err = a.projectNames(ctx, c.actor)
	}
	if err == nil {
		out.ReadmeFromProject, err = a.readmeFromProject(ctx, u)
	}
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	out.Status = ownStatusJSON{Message: st.Message, Availability: st.Availability}
	if !st.ExpiresAt.IsZero() {
		out.Status.ExpiresAt = &st.ExpiresAt
	}
	for _, l := range links {
		out.Links = append(out.Links, ownLinkJSON{Label: l.Label, URL: l.URL})
	}
	out.Pins = named(pins, names)
	ok(w, out)
}

func (a *API) ownProfileGet(w http.ResponseWriter, r *http.Request, c caller) {
	com, u, good := a.ownProfile(w, r, c, authz.UserRead)
	if !good {
		return
	}
	a.ownProfileBody(w, r, c, com, u)
}

// ownProfilePatch valida todo antes de guardar nada.
func (a *API) ownProfilePatch(w http.ResponseWriter, r *http.Request, c caller) {
	com, u, good := a.ownProfile(w, r, c, authz.UserProfile)
	if !good {
		return
	}
	var in ownProfileIn
	if !strictJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	var fields []string

	about := accounts.ProfileInput{DisplayName: u.DisplayName, Bio: u.Bio, Company: u.Company, Location: u.Location}
	aboutChanged := false
	for _, f := range []struct {
		name string
		from *string
		to   *string
	}{{"display_name", in.DisplayName, &about.DisplayName}, {"bio", in.Bio, &about.Bio}, {"company", in.Company, &about.Company}, {"location", in.Location, &about.Location}} {
		if f.from != nil {
			*f.to, aboutChanged = *f.from, true
			fields = append(fields, f.name)
		}
	}
	if aboutChanged && a.d.Accounts == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las cuentas no están disponibles.")
		return
	}

	var links []community.Link
	if in.Links != nil {
		var labels, urls []string
		for _, l := range *in.Links {
			labels, urls = append(labels, l.Label), append(urls, l.URL)
		}
		var err error
		if links, err = community.CleanLinks(labels, urls); err != nil {
			a.failCommunity(w, err)
			return
		}
		fields = append(fields, "links")
	}

	var status community.Status
	if in.Status != nil {
		var err error
		if status, err = community.CleanStatus(in.Status.Message, in.Status.Availability); err == nil {
			status.ExpiresAt, err = community.StatusExpiry(in.Status.Expires, time.Now())
		}
		if err != nil {
			a.failCommunity(w, err)
			return
		}
		fields = append(fields, "status")
	}

	var readme string
	if in.Readme != nil {
		fromProject, err := a.readmeFromProject(ctx, u)
		if err != nil {
			a.failCommunity(w, err)
			return
		}
		if fromProject {
			invalidProfile(w, "Tu presentación sale del proyecto `perfil`: cámbiala allí.")
			return
		}
		if readme, err = community.CleanProfileReadme(*in.Readme); err != nil {
			a.failCommunity(w, err)
			return
		}
		fields = append(fields, "readme")
	}

	var pins []uuid.UUID
	if in.Pins != nil {
		if len(*in.Pins) > community.MaxPins {
			invalidProfile(w, "Se pueden fijar hasta 6 proyectos.")
			return
		}
		if pins, good = a.readableRefs(w, r, c, *in.Pins); !good {
			return
		}
		allowed, err := a.pinnable(ctx, com, u)
		if err != nil {
			a.failCommunity(w, err)
			return
		}
		for i, id := range pins {
			if !allowed[id] || slices.Contains(pins[:i], id) {
				invalidProfile(w, "Solo se fijan, sin repetir, proyectos públicos de tus organizaciones o donde ya entraron cambios tuyos.")
				return
			}
		}
		fields = append(fields, "pins")
	}

	if in.Hidden != nil {
		if !c.actor.IsHuman() {
			fail(w, http.StatusForbidden, "forbidden", "Ocultar o mostrar un perfil lo hace una persona. De un agente lo decide quien responde por él.")
			return
		}
		fields = append(fields, "hidden")
	}

	if len(fields) == 0 {
		invalidProfile(w, "No mandaste nada que cambiar.")
		return
	}
	if aboutChanged {
		// Sobre la cuenta recién leída: lo que no llegó no pisa lo que cambiara mientras tanto.
		now, err := a.d.Q.GetUser(ctx, u.ID)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
			return
		}
		about = accounts.ProfileInput{DisplayName: now.DisplayName, Bio: now.Bio, Company: now.Company, Location: now.Location}
		for _, f := range []struct {
			from *string
			to   *string
		}{{in.DisplayName, &about.DisplayName}, {in.Bio, &about.Bio}, {in.Company, &about.Company}, {in.Location, &about.Location}} {
			if f.from != nil {
				*f.to = *f.from
			}
		}
		if _, err := a.d.Accounts.UpdateOwnProfile(ctx, accounts.Caller{Actor: c.actor, IP: c.ip}, about); err != nil {
			a.failAccounts(w, err)
			return
		}
	}
	var err error
	if in.Readme != nil {
		err = a.d.Q.SetUserProfileReadme(ctx, store.SetUserProfileReadmeParams{ID: u.ID, ProfileReadme: readme})
	}
	if err == nil && in.Pins != nil {
		err = com.SetPins(ctx, community.UserOwner(u.ID), pins)
	}
	if err == nil && in.Status != nil {
		err = com.SetStatus(ctx, u.ID, status)
	}
	if err == nil && in.Links != nil {
		err = com.SetLinks(ctx, u.ID, links)
	}
	if err == nil && in.Hidden != nil {
		err = a.d.Q.SetUserProfileHidden(ctx, store.SetUserProfileHiddenParams{ID: u.ID, ProfileHidden: *in.Hidden})
	}
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	a.au.Log(context.WithoutCancel(ctx), audit.Event{Action: audit.ProfileUpdated, ResourceKind: u.Kind, ResourceID: u.Handle, IP: c.ip,
		Detail: map[string]any{"campos": fields, "origen": "api"}}.By(c.actor))
	if u, err = a.d.Q.GetUser(ctx, u.ID); err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	a.ownProfileBody(w, r, c, com, u)
}

// ---- listas ----

func (a *API) ownListBody(ctx context.Context, com *community.Service, u store.User, l community.ProjectList, names map[uuid.UUID]string) (ownListJSON, error) {
	ids, err := com.ListItems(ctx, l.ID)
	return ownListJSON{Slug: l.Slug, Name: l.Name, Description: l.Description, Private: !l.Public, Projects: named(ids, names),
		URL: a.webURL("/u/" + u.Handle + "/listas/" + l.Slug)}, err
}

func (a *API) ownListOut(w http.ResponseWriter, r *http.Request, c caller, com *community.Service, u store.User, slug string, status int) {
	ctx := r.Context()
	l, err := com.ListBySlug(ctx, community.UserOwner(u.ID), slug)
	var names map[uuid.UUID]string
	if err == nil {
		names, err = a.projectNames(ctx, c.actor)
	}
	var out ownListJSON
	if err == nil {
		out, err = a.ownListBody(ctx, com, u, l, names)
	}
	if err != nil {
		a.failList(w, err)
		return
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(out)
}

func (a *API) failList(w http.ResponseWriter, err error) {
	if errors.Is(err, community.ErrNotFound) {
		fail(w, http.StatusNotFound, "not_found", "No tienes esa lista.")
		return
	}
	a.failCommunity(w, err)
}

func (a *API) ownLists(w http.ResponseWriter, r *http.Request, c caller) {
	com, u, good := a.ownProfile(w, r, c, authz.UserRead)
	if !good {
		return
	}
	ctx := r.Context()
	lists, err := com.ListsOf(ctx, community.UserOwner(u.ID), true)
	var names map[uuid.UUID]string
	if err == nil {
		names, err = a.projectNames(ctx, c.actor)
	}
	out := ownListsJSON{Data: []ownListJSON{}}
	for i := 0; err == nil && i < len(lists); i++ {
		var row ownListJSON
		row, err = a.ownListBody(ctx, com, u, lists[i], names)
		out.Data = append(out.Data, row)
	}
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	ok(w, out)
}

func (a *API) ownListGet(w http.ResponseWriter, r *http.Request, c caller) {
	com, u, good := a.ownProfile(w, r, c, authz.UserRead)
	if !good {
		return
	}
	a.ownListOut(w, r, c, com, u, r.PathValue("slug"), http.StatusOK)
}

// ownListMove es el proyecto que sube o baja un puesto (uuid.Nil: ninguno) y los que quien llama ve.
func (a *API) ownListMove(w http.ResponseWriter, r *http.Request, c caller, in ownListIn) (id uuid.UUID, up bool, names map[uuid.UUID]string, good bool) {
	ref := in.MoveDown
	if in.MoveUp != "" {
		ref, up = in.MoveUp, true
	}
	switch {
	case in.MoveUp != "" && in.MoveDown != "":
		invalidProfile(w, "Manda move_up o move_down, no los dos.")
		return uuid.Nil, false, nil, false
	case ref == "":
		return uuid.Nil, false, nil, true
	}
	ids, good := a.readableRefs(w, r, c, []string{ref})
	if !good || len(ids) != 1 {
		return uuid.Nil, false, nil, false
	}
	names, err := a.projectNames(r.Context(), c.actor)
	if err != nil {
		a.failCommunity(w, err)
		return uuid.Nil, false, nil, false
	}
	return ids[0], up, names, true
}

// ownListChanges resuelve lo que se pone y se quita antes de escribir nada. Solo entra lo destacado.
func (a *API) ownListChanges(w http.ResponseWriter, r *http.Request, c caller, com *community.Service, u store.User, in ownListIn) (add, remove []uuid.UUID, good bool) {
	if add, good = a.readableRefs(w, r, c, in.AddProjects); !good {
		return nil, nil, false
	}
	if remove, good = a.readableRefs(w, r, c, in.RemoveProjects); !good {
		return nil, nil, false
	}
	if len(add) == 0 {
		return add, remove, true
	}
	starred, err := com.StarredIDs(r.Context(), u.ID, 10000)
	if err != nil {
		a.failCommunity(w, err)
		return nil, nil, false
	}
	for _, id := range add {
		if !slices.Contains(starred, id) {
			invalidProfile(w, "A una lista solo se añaden proyectos que ya destacaste.")
			return nil, nil, false
		}
	}
	return add, remove, true
}

// listFits contesta 422 si lo que quedaría en la lista pasa del tope, antes de escribir nada.
func listFits(w http.ResponseWriter, have, add, remove []uuid.UUID) bool {
	left := map[uuid.UUID]bool{}
	for _, id := range have {
		left[id] = true
	}
	for _, id := range remove {
		delete(left, id)
	}
	for _, id := range add {
		left[id] = true
	}
	if len(left) <= community.MaxListItems {
		return true
	}
	invalidProfile(w, "Una lista admite hasta "+strconv.Itoa(community.MaxListItems)+" proyectos.")
	return false
}

func (a *API) applyList(ctx context.Context, com *community.Service, l community.ProjectList, add, remove []uuid.UUID) error {
	for _, id := range remove {
		if err := com.RemoveFromList(ctx, l, id); err != nil {
			return err
		}
	}
	// Cada uno entra al principio: del último al primero quedan en el orden pedido.
	for i := len(add) - 1; i >= 0; i-- {
		if err := com.AddToList(ctx, l, add[i]); err != nil {
			return err
		}
	}
	return nil
}

func (a *API) auditOwnList(r *http.Request, c caller, action string, l community.ProjectList) {
	a.au.Log(context.WithoutCancel(r.Context()), audit.Event{Action: action, ResourceKind: "project_list", ResourceID: l.ID.String(), IP: c.ip,
		Detail: map[string]any{"lista": l.Slug, "origen": "api"}}.By(c.actor))
}

func (a *API) ownListCreate(w http.ResponseWriter, r *http.Request, c caller) {
	com, u, good := a.ownProfile(w, r, c, authz.UserProfile)
	if !good {
		return
	}
	var in ownListIn
	if !strictJSON(w, r, &in) {
		return
	}
	add, _, good := a.ownListChanges(w, r, c, com, u, ownListIn{AddProjects: in.AddProjects})
	if !good {
		return
	}
	var name, desc string
	if in.Name != nil {
		name = *in.Name
	}
	if in.Description != nil {
		desc = *in.Description
	}
	if !listFits(w, nil, add, nil) {
		return
	}
	l, err := com.CreateList(r.Context(), community.UserOwner(u.ID), name, desc, in.Private == nil || !*in.Private)
	if err != nil {
		a.failList(w, err)
		return
	}
	if err := a.applyList(r.Context(), com, l, add, nil); err != nil {
		// La lista es de esta petición: a medias no se queda, y repetirla no crea otra.
		if derr := com.DeleteList(context.WithoutCancel(r.Context()), l); derr != nil {
			slog.Warn("api: una lista quedó creada sin sus proyectos", "lista", l.ID, "error", derr)
		}
		a.failList(w, err)
		return
	}
	a.auditOwnList(r, c, audit.ProfileListCreated, l)
	a.ownListOut(w, r, c, com, u, l.Slug, http.StatusCreated)
}

func (a *API) ownListPatch(w http.ResponseWriter, r *http.Request, c caller) {
	com, u, good := a.ownProfile(w, r, c, authz.UserProfile)
	if !good {
		return
	}
	var in ownListIn
	if !strictJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	l, err := com.ListBySlug(ctx, community.UserOwner(u.ID), r.PathValue("slug"))
	if err != nil {
		a.failList(w, err)
		return
	}
	add, remove, good := a.ownListChanges(w, r, c, com, u, in)
	if !good {
		return
	}
	move, up, names, good := a.ownListMove(w, r, c, in)
	if !good {
		return
	}
	name, desc, public := l.Name, l.Description, l.Public
	if in.Name != nil {
		name = *in.Name
	}
	if in.Description != nil {
		desc = *in.Description
	}
	if in.Private != nil {
		public = !*in.Private
	}
	if len(add) > 0 {
		have, err := com.ListItems(ctx, l.ID)
		if err != nil {
			a.failList(w, err)
			return
		}
		if !listFits(w, have, add, remove) {
			return
		}
	}
	if err = com.UpdateList(ctx, l, name, desc, public); err == nil {
		err = a.applyList(ctx, com, l, add, remove)
	}
	if err == nil && move != uuid.Nil { // lo que quien llama no ve se salta, como en la web
		err = com.MoveInList(ctx, l, move, up, func(id uuid.UUID) bool { _, seen := names[id]; return seen })
	}
	if err != nil {
		a.failList(w, err)
		return
	}
	a.auditOwnList(r, c, audit.ProfileListUpdated, l)
	a.ownListOut(w, r, c, com, u, l.Slug, http.StatusOK)
}

func (a *API) ownListDelete(w http.ResponseWriter, r *http.Request, c caller) {
	com, u, good := a.ownProfile(w, r, c, authz.UserProfile)
	if !good {
		return
	}
	l, err := com.ListBySlug(r.Context(), community.UserOwner(u.ID), r.PathValue("slug"))
	if err == nil {
		err = com.DeleteList(r.Context(), l)
	}
	if err != nil {
		a.failList(w, err)
		return
	}
	a.auditOwnList(r, c, audit.ProfileListDeleted, l)
	w.WriteHeader(http.StatusNoContent)
}

func init() {
	docs["GET /api/v1/user/profile"] = opDoc{Tag: tCuenta, Summary: "Tu perfil público", Perm: authz.UserRead, Resp: ownProfileJSON{}}
	docs["PATCH /api/v1/user/profile"] = opDoc{Tag: tCuenta, Summary: "Cambiar tu perfil público", Perm: authz.UserProfile, Body: ownProfileIn{}, Resp: ownProfileJSON{},
		Desc: "Lo que no se manda se queda; `links` y `pins` reemplazan. Un campo que no esté en la lista se rechaza. Nada de correo, contraseña, passkeys ni sesiones."}
	docs["GET /api/v1/user/lists"] = opDoc{Tag: tCommunity, Summary: "Tus listas de proyectos", Perm: authz.UserRead, Resp: ownListsJSON{}}
	docs["POST /api/v1/user/lists"] = opDoc{Tag: tCommunity, Summary: "Crear una lista de proyectos", Perm: authz.UserProfile, Body: ownListIn{}, Resp: ownListJSON{}, Status: 201}
	docs["GET /api/v1/user/lists/{slug}"] = opDoc{Tag: tCommunity, Summary: "Una de tus listas", Perm: authz.UserRead, Resp: ownListJSON{}}
	docs["PATCH /api/v1/user/lists/{slug}"] = opDoc{Tag: tCommunity, Summary: "Cambiar una lista", Perm: authz.UserProfile, Body: ownListIn{}, Resp: ownListJSON{},
		Desc: "`add_projects` solo admite proyectos que ya destacaste. `move_up` o `move_down` (organización/proyecto) lo sube o lo baja un puesto."}
	docs["DELETE /api/v1/user/lists/{slug}"] = opDoc{Tag: tCommunity, Summary: "Borrar una lista", Perm: authz.UserProfile, NoContent: true,
		Desc: "Borra la lista; los proyectos siguen destacados."}
}
