package api

// Hacer pública o privada una organización (internal/accounts/organizaciones_privadas.go), lo mismo que en su presentación.
// Con un token hace falta org.visibility marcado.

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
)

const orgVisibilityPath = "/api/v1/orgs/{org}/visibility"

type orgVisibilityIn struct {
	Private *bool `json:"private"`
}

type orgVisibilityJSON struct {
	Private bool `json:"private"`
	// Blockers es lo público que hay que resolver antes de hacerla privada; con algo aquí no se cambió nada.
	Blockers []string `json:"blockers"`
}

func init() {
	docs["PUT "+orgVisibilityPath] = opDoc{Tag: tOrgs, Summary: "Hacer pública o privada una organización", Perm: authz.OrgVisibility, Body: orgVisibilityIn{}, Resp: orgVisibilityJSON{},
		Desc: "Pide `org.visibility` marcado (token personal, sesión de `jh` o token de un agente cuyo responsable sea dueño) y sin recortar a proyectos. " +
			"Para hacerla privada no puede colgar de ella nada público: si queda algo, no cambia nada y lo lista en `blockers`."}
}

func (a *API) registerOrgVisibility() {
	a.handle("PUT "+orgVisibilityPath, a.need(a.orgVisibilityPut))
}

func (a *API) orgVisibilityPut(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	org, err := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la organización.")
		return
	}
	found := err == nil
	if found && (c.actor.Token == nil || c.actor.Token.ProjectBounded(org.ID) || !a.d.Authz.Can(ctx, c.actor, authz.OrgVisibility, authz.OrgRes(org.ID))) {
		if role, rerr := a.d.Authz.OrgRole(ctx, c.actor, org.ID); rerr == nil && role != authz.RoleNone {
			a.deny(w, r, c, authz.OrgVisibility, "org", org.Slug)
			return
		}
		found = false
	}
	if !found {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return
	}
	var in orgVisibilityIn
	if !a.accountsReady(w) || !readStrict(w, r, &in) {
		return
	}
	if in.Private == nil {
		failDetails(w, http.StatusBadRequest, "invalid_request", "Manda `private`.", campoerr.Dato{Field: "private", Expected: "true o false"})
		return
	}
	left, err := a.d.Accounts.SetOrgPrivate(ctx, accounts.Caller{Actor: c.actor, IP: c.ip}, org, *in.Private)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	out := orgVisibilityJSON{Private: *in.Private, Blockers: publicBlockers(org.Slug, left)}
	if len(out.Blockers) > 0 {
		out.Private = org.Private
	}
	ok(w, out)
}

// publicBlockers nombra lo público que impide hacerla privada. Quien llega aquí es dueño.
func publicBlockers(org string, left accounts.PublicThings) []string {
	out := []string{}
	for _, p := range left.Projects {
		out = append(out, "proyecto público "+org+"/"+p.Slug)
	}
	for _, b := range left.Boards {
		out = append(out, "tablero público #"+strconv.Itoa(int(b.Number))+" "+b.Title)
	}
	if left.Sponsor {
		out = append(out, "la página de patrocinio, activa")
	}
	for _, x := range left.Collections {
		out = append(out, "colección en Explorar "+x.Slug)
	}
	for _, x := range left.Agents {
		out = append(out, "agente con perfil público @"+x.Handle)
	}
	return out
}
