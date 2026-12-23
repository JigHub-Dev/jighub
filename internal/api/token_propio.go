package api

// El token cambia su propio secreto (internal/tokens/rotar_propio.go). No hay herramienta MCP: el secreto nuevo acabaría en la
// conversación y la conexión seguiría configurada con el viejo.
//
//	POST /api/v1/user/token/rotate

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
)

const rotateOwnRoute = "/api/v1/user/token/rotate"

func (a *API) registerOwnToken() { a.handle("POST "+rotateOwnRoute, a.need(a.rotateOwnToken)) }

type rotatedTokenJSON struct {
	// Token es el secreto nuevo. No se vuelve a mostrar.
	Token string    `json:"token"`
	Info  tokenJSON `json:"info"`
}

func init() {
	idemSkip["POST "+rotateOwnRoute] = true // repetir con el secreto viejo ya no identifica: no hay nada que recordar
	crossOrg["POST "+rotateOwnRoute] = "el token de quien llama es de su cuenta, no de una organización"
	docs["POST "+rotateOwnRoute] = opDoc{Tag: tCuenta, Summary: "Cambiar el secreto del token de esta petición", Perm: authz.Action(""),
		Resp: rotatedTokenJSON{},
		Desc: "Devuelve un secreto nuevo para el mismo token (`jh_pat_` o `jh_agt_`): mismos permisos y proyectos, misma fecha de " +
			"vencimiento. El anterior deja de valer al instante, así que guarda la respuesta antes de seguir. No pide ningún permiso " +
			"y no sirve con sesiones ni con aplicaciones, que se renuevan solas."}
}

func (a *API) rotateOwnToken(w http.ResponseWriter, r *http.Request, c caller) {
	if a.d.Tokens == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Los tokens no están disponibles en este servidor.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	raw, tok, err := a.d.Tokens.RotateOwn(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip})
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	info := tokenJSON{ID: tok.ID.String(), Name: tok.Name, Permissions: tok.Permissions, ExpiresAt: tok.ExpiresAt.Time, DeployEnvironments: tok.DeployEnvironments}
	for _, id := range tok.ProjectIds {
		info.ProjectIDs = append(info.ProjectIDs, id.String())
	}
	ok(w, rotatedTokenJSON{Token: raw, Info: info})
}
