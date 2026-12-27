package api

// La página de una organización en GET /api/v1/orgs/{org}/profile: qué hace y quién está, con las reglas de la web
// (web/perfiles.go y community/org_pagina.go). Sus proyectos son GET /api/v1/orgs/{org}/projects.
//
// Cambiarla es de sus dueños: en la web, o por aquí con org.profile marcado (org_pagina_editar.go).

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

// orgPeopleMax es cuántos miembros van en la respuesta.
const orgPeopleMax = 200

type orgPersonJSON struct {
	Handle string `json:"handle"`
	Name   string `json:"display_name"`
	Kind   string `json:"kind"`           // person | agent
	Role   string `json:"role,omitempty"` // vacío: un agente a cargo de la organización que no es miembro
}

// orgPage rellena en out lo que la web enseña de la página. Quien llama ya comprobó que quien pide ve la organización.
func (a *API) orgPage(ctx context.Context, c caller, com *community.Service, org store.Organization, out *orgProfileJSON) error {
	out.Website, out.Links, out.Pins, out.People = org.Website, []ownLinkJSON{}, []string{}, []orgPersonJSON{}
	verified, err := com.OrgVerifiedDomain(ctx, org.ID, org.Website)
	if err != nil {
		return err
	}
	out.VerifiedDomain = verified
	hash, err := com.OrgImageHash(ctx, org.ID)
	if err != nil {
		return err
	}
	if hash != "" {
		out.ImageURL = a.webURL("/orgs/" + org.Slug + "/imagen?v=" + hash)
	}
	links, err := com.OrgLinks(ctx, org.ID)
	if err != nil {
		return err
	}
	for _, l := range links {
		out.Links = append(out.Links, ownLinkJSON{Label: l.Label, URL: l.URL})
	}
	contact, err := com.OrgContact(ctx, org.ID)
	if err != nil {
		return err
	}
	out.Location, out.ContactEmail = contact.Location, contact.Email
	pins, err := com.Pins(ctx, community.OrgOwner(org.ID))
	if err != nil {
		return err
	}
	names, err := a.projectNames(ctx, c.actor)
	if err != nil {
		return err
	}
	out.Pins = named(pins, names)
	if err := orgPageReleases(ctx, com, org.Slug, names, out); err != nil {
		return err
	}
	// El README sale del proyecto `perfil` si existe; si quien pide no lo lee, no va ni el guardado (como en la web).
	home := false
	if p, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: profileHome}); err == nil {
		home = true
		if p.JigdDoubtMs == nil && a.d.Authz.Can(ctx, c.actor, authz.ProjectRead, authz.ProjectRes(p)) {
			out.ReadmeProject = org.Slug + "/" + p.Slug
		}
	}
	if !home {
		out.Readme = org.ProfileReadme
	}
	// Solo para miembros: org.read pide un rol en la organización, y en un token, ese permiso.
	if a.d.Authz.Can(ctx, c.actor, authz.OrgRead, authz.OrgRes(org.ID)) {
		if out.MemberReadme, err = com.MemberReadme(ctx, org.ID); err != nil {
			return err
		}
	}
	people, err := com.OrgPeople(ctx, org.ID, orgPeopleMax)
	if err != nil {
		return err
	}
	for _, p := range people {
		row := orgPersonJSON{Handle: p.Handle, Name: p.Name, Kind: p.Kind}
		if p.Role != authz.RoleNone {
			row.Role = string(p.Role)
		}
		out.People = append(out.People, row)
	}
	return nil
}

// matchesProject dice si el proyecto tiene want (en minúsculas) en su nombre corto, nombre, descripción o temas.
func matchesProject(p store.Project, want string) bool {
	return want == "" || strings.Contains(strings.ToLower(strings.Join(append([]string{p.Slug, p.Name, p.Description}, p.Topics...), "\n")), want)
}

type orgReleaseJSON struct {
	Project string    `json:"project"` // organización/proyecto
	Tag     string    `json:"tag"`
	Title   string    `json:"title"`
	At      time.Time `json:"published_at"`
}

// orgPageReleases son las cinco últimas versiones de los proyectos de la organización que quien llama ve (names).
func orgPageReleases(ctx context.Context, com *community.Service, slug string, names map[uuid.UUID]string, out *orgProfileJSON) error {
	var ids []uuid.UUID
	for id, name := range names {
		if strings.HasPrefix(name, slug+"/") {
			ids = append(ids, id)
		}
	}
	rows, err := com.OrgReleases(ctx, ids, 5)
	if err != nil {
		return err
	}
	out.Releases = []orgReleaseJSON{}
	for _, v := range rows {
		out.Releases = append(out.Releases, orgReleaseJSON{Project: names[v.ProjectID], Tag: v.Tag, Title: v.Title, At: v.At})
	}
	return nil
}

type orgListingJSON struct {
	Org    string `json:"org"`
	Listed bool   `json:"listed"` // sales en la página de la organización
}

type orgListingIn struct {
	Listed *bool `json:"listed"`
}

func init() {
	docs["GET /api/v1/orgs/{org}/membership"] = opDoc{Tag: tOrgs, Summary: "Si sales en la página de la organización", Perm: authz.UserRead, Resp: orgListingJSON{},
		Desc: "Lo tuyo en una organización de la que eres miembro; a quien no lo es se le contesta 404."}
	docs["PUT /api/v1/orgs/{org}/membership"] = opDoc{Tag: tOrgs, Summary: "Salir o no en la página de la organización", Perm: authz.UserProfile, Body: orgListingIn{}, Resp: orgListingJSON{},
		Desc: "Cada miembro decide lo suyo con `listed`. Pide `user.profile` marcado en el token."}
}

// orgListingGet y orgListingPut son lo propio de quien llama: si sale en la página de una organización suya. A quien no es
// miembro se le contesta lo mismo que si no existiera.
func (a *API) orgListingGet(w http.ResponseWriter, r *http.Request, c caller) {
	com, u, good := a.ownProfile(w, r, c, authz.UserRead)
	if !good {
		return
	}
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if sinLeer(w, r, err) {
		return
	}
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No eres miembro de esa organización.")
		return
	}
	member, listed, err := com.Listing(r.Context(), org.ID, u.ID)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	if !member {
		fail(w, http.StatusNotFound, "not_found", "No eres miembro de esa organización.")
		return
	}
	ok(w, orgListingJSON{Org: org.Slug, Listed: listed})
}

func (a *API) orgListingPut(w http.ResponseWriter, r *http.Request, c caller) {
	com, u, good := a.ownProfile(w, r, c, authz.UserProfile)
	if !good {
		return
	}
	var in orgListingIn
	if !strictJSON(w, r, &in) {
		return
	}
	if in.Listed == nil {
		invalidProfile(w, "Falta `listed` (true o false).")
		return
	}
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if sinLeer(w, r, err) {
		return
	}
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No eres miembro de esa organización.")
		return
	}
	found, err := com.SetListing(r.Context(), org.ID, u.ID, *in.Listed)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	if !found {
		fail(w, http.StatusNotFound, "not_found", "No eres miembro de esa organización.")
		return
	}
	a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &org.ID, Action: audit.OrgMemberListing, ResourceKind: "org", ResourceID: org.Slug,
		IP: c.ip, Detail: map[string]any{"sale": *in.Listed, "origen": "api"}}.By(c.actor))
	ok(w, orgListingJSON{Org: org.Slug, Listed: *in.Listed})
}
