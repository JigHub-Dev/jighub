package api

// Cambiar por la API lo que la organización enseña de sí misma, con org.profile marcado. Las reglas son las de la web
// (community/org_pagina.go y accounts/org_nombre.go). El nombre corto no se cambia aquí.

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/store"
)

// orgPageEditIn cambia solo lo que viene. links reemplaza la lista entera.
type orgPageEditIn struct {
	Name         *string        `json:"name,omitempty"`
	Description  *string        `json:"description,omitempty"`
	Website      *string        `json:"website,omitempty"`
	Links        *[]ownLinkJSON `json:"links,omitempty"`
	Readme       *string        `json:"readme,omitempty"`
	MemberReadme *string        `json:"member_readme,omitempty"`
	Pins         *[]string      `json:"pins,omitempty"` // organización/proyecto; la lista entera
	Location     *string        `json:"location,omitempty"`
	ContactEmail *string        `json:"contact_email,omitempty"` // se publica en la página; vacío lo quita
}

type orgPageEditJSON struct {
	Name        string        `json:"name"`
	Description string        `json:"description"`
	Website     string        `json:"website"`
	Links       []ownLinkJSON `json:"links"`
	Location    string        `json:"location"`
	Email       string        `json:"contact_email"`
}

const orgPageEditRoute = "PATCH /api/v1/orgs/{org}/profile"

func (a *API) registerOrgPageEdit() {
	a.handle(orgPageEditRoute, a.need(a.orgPageEdit))
}

func init() {
	docs[orgPageEditRoute] = opDoc{Tag: tOrgs, Summary: "Cambiar la página de una organización", Perm: authz.OrgProfile, Body: orgPageEditIn{}, Resp: orgPageEditJSON{},
		Desc: "Nombre visible, descripción, sitio, lugar (`location`), correo de contacto publicado (`contact_email`), enlaces (la lista entera), presentación (`readme`), texto para miembros (`member_readme`) y proyectos fijados (`pins`, hasta 6 proyectos públicos de la organización); solo cambia lo que viene. " +
			"Con un proyecto `perfil`, la presentación es su README.md y `readme` se rechaza. Pide `org.profile` marcado (token personal, sesión de `jh` o token de un agente cuyo responsable sea dueño) y sin recortar a proyectos."}
}

// orgForPage es la organización que la credencial puede editar. A quien no es de ella se le contesta como si no existiera.
func (a *API) orgForPage(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, bool) {
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la organización.")
		return org, false
	}
	if err == nil {
		if c.actor.Token != nil && !c.actor.Token.ProjectBounded(org.ID) && a.d.Authz.Can(r.Context(), c.actor, authz.OrgProfile, authz.OrgRes(org.ID)) {
			return org, a.accountsReady(w)
		}
		if role, rerr := a.d.Authz.OrgRole(r.Context(), c.actor, org.ID); rerr == nil && role != authz.RoleNone {
			a.deny(w, r, c, authz.OrgProfile, "org", org.Slug)
			return org, false
		}
	}
	fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
	return org, false
}

func (a *API) orgPageEdit(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	org, good := a.orgForPage(w, r, c)
	if !good {
		return
	}
	com, good := a.community(w)
	if !good {
		return
	}
	var in orgPageEditIn
	if !strictJSON(w, r, &in) {
		return
	}
	if in == (orgPageEditIn{}) {
		invalidProfile(w, "No mandaste nada que cambiar.")
		return
	}
	caller := accounts.Caller{Actor: c.actor, IP: c.ip}

	// Todo se valida antes de escribir nada: o entra todo o nada.
	links, err := com.OrgLinks(ctx, org.ID)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	description, website := org.Description, org.Website
	if in.Description != nil {
		description = *in.Description
	}
	if in.Website != nil {
		website = *in.Website
	}
	var labels, urls []string
	if in.Links != nil {
		if len(*in.Links) > community.MaxProfileLinks {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "Son 5 enlaces como mucho.", campoerr.Dato{Field: "links", Max: community.MaxProfileLinks})
			return
		}
		for _, l := range *in.Links {
			labels, urls = append(labels, l.Label), append(urls, l.URL)
		}
	} else {
		for _, l := range links {
			labels, urls = append(labels, l.Label), append(urls, l.URL)
		}
	}
	about, err := community.CleanOrgAbout(description, website, labels, urls)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	contact, err := com.OrgContact(ctx, org.ID)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	if in.Location != nil {
		contact.Location = *in.Location
	}
	if in.ContactEmail != nil {
		contact.Email = *in.ContactEmail
	}
	if contact, err = community.CleanOrgContact(contact.Location, contact.Email); err != nil {
		a.failCommunity(w, err)
		return
	}
	var readme, members string
	if in.Readme != nil {
		if _, err := a.d.Q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: profileHome}); err == nil {
			fail(w, http.StatusConflict, "conflict", "La presentación sale del README.md del proyecto `"+profileHome+"`: cámbiala entrando un cambio ahí.")
			return
		} else if !errors.Is(err, pgx.ErrNoRows) {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el proyecto.")
			return
		}
		if readme, err = community.CleanProfileReadme(*in.Readme); err != nil {
			a.failCommunity(w, campoerr.Con(err, campoerr.Dato{Field: "readme", Expected: "hasta 10000 caracteres de texto"}))
			return
		}
	}
	if in.MemberReadme != nil {
		if members, err = community.CleanProfileReadme(*in.MemberReadme); err != nil {
			a.failCommunity(w, campoerr.Con(err, campoerr.Dato{Field: "member_readme", Expected: "hasta 10000 caracteres de texto"}))
			return
		}
	}
	var pins []uuid.UUID
	if in.Pins != nil {
		if pins, good = a.orgPins(w, r, com, org, *in.Pins); !good {
			return
		}
	}
	name := org.Name
	if in.Name != nil {
		if name, err = a.d.Accounts.CleanOrgName(ctx, caller, org, *in.Name); err != nil {
			a.failAccounts(w, err)
			return
		}
	}

	if name != org.Name {
		if err := a.d.Accounts.SetOrgName(ctx, caller, org, name); err != nil {
			a.failAccounts(w, err)
			return
		}
	}
	if in.Description != nil || in.Website != nil || in.Links != nil {
		if err := com.SetOrgAbout(ctx, org.ID, about); err != nil {
			a.failCommunity(w, err)
			return
		}
	}
	if in.Location != nil || in.ContactEmail != nil {
		if err := com.SetOrgContact(ctx, org.ID, contact); err != nil {
			a.failCommunity(w, err)
			return
		}
	}
	if in.MemberReadme != nil {
		if err := com.SetMemberReadme(ctx, org.ID, members); err != nil {
			a.failCommunity(w, err)
			return
		}
	}
	if in.Readme != nil {
		if err := a.d.Q.SetOrgProfileReadme(ctx, store.SetOrgProfileReadmeParams{ID: org.ID, ProfileReadme: readme}); err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo guardar la presentación.")
			return
		}
	}
	if in.Pins != nil {
		if err := com.SetPins(ctx, community.OrgOwner(org.ID), pins); err != nil {
			a.failCommunity(w, err)
			return
		}
	}
	if in.Description != nil || in.Website != nil || in.Links != nil || in.Readme != nil || in.MemberReadme != nil || in.Pins != nil || in.Location != nil || in.ContactEmail != nil {
		a.au.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &org.ID, Action: audit.OrgPageUpdated, ResourceKind: "org", ResourceID: org.Slug,
			IP: c.ip, Detail: map[string]any{"origen": "api"}}.By(c.actor))
	}
	out := orgPageEditJSON{Name: name, Description: about.Description, Website: about.Website, Links: []ownLinkJSON{}, Location: contact.Location, Email: contact.Email}
	for _, l := range about.Links {
		out.Links = append(out.Links, ownLinkJSON{Label: l.Label, URL: l.URL})
	}
	ok(w, out)
}
