package api

// Topes de abiertos a la vez de toda una organización para quien no es del proyecto (community/topes_abiertos.go): se suman a
// los de cada proyecto. Los pone una persona que la dirige; un agente solo los lee. Quien no es de la organización los ve en
// `GET …/contributing` de cualquiera de sus proyectos (participation.org_open_caps).
//
//	GET   /api/v1/orgs/{org}/moderation/open-caps
//	PATCH /api/v1/orgs/{org}/moderation/open-caps  {"issues": 10, "proposals": 5, "discussions": 0}

import (
	"net/http"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/community"
)

const orgOpenCapsPath = "/api/v1/orgs/{org}/moderation/open-caps"

func (a *API) registerOrgOpenCaps() {
	a.handle("GET "+orgOpenCapsPath, a.need(a.orgOpenCapsGet))
	a.handle("PATCH "+orgOpenCapsPath, a.need(a.orgOpenCapsSet))
}

func init() {
	docs["GET "+orgOpenCapsPath] = opDoc{Tag: tCommunity, Summary: "Topes de abiertos a la vez de la organización", Perm: authz.OrgRead, Resp: openCapsJSON{},
		Desc: "Cuántos issues, propuestas y discusiones puede tener abiertos a la vez, entre todos los proyectos de la organización, quien no tiene un rol en el proyecto donde escribe. 0 es sin tope."}
	docs["PATCH "+orgOpenCapsPath] = opDoc{Tag: tCommunity, Summary: "Poner los topes de abiertos de la organización", Perm: authz.OrgDefaults, Body: openCapsIn{}, Resp: openCapsJSON{},
		Desc: "Apagados por omisión. Se aplican además de los de cada proyecto; lo que no se manda no cambia y 0 quita el tope. Solo personas que dirigen la organización, con `org.defaults` marcado en el token: a un agente se le contesta 403. Quien choca con uno recibe 409 `open_limit_reached` con `details.scope` = `organization` (en propuestas, 422 con un mensaje que lo dice)."}
}

func (a *API) orgOpenCapsGet(w http.ResponseWriter, r *http.Request, c caller) {
	if a.com.Com == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La capa de comunidad no está disponible.")
		return
	}
	org, good := a.readableOrg(w, r, c)
	if !good {
		return
	}
	caps, err := a.com.Com.OrgOpenCapsOf(r.Context(), org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los topes.")
		return
	}
	ok(w, openCapsOut(caps))
}

// orgOpenCapsSet es de personas, con org.defaults marcado: un agente no modera aunque su token lo lleve.
func (a *API) orgOpenCapsSet(w http.ResponseWriter, r *http.Request, c caller) {
	if a.com.Com == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La capa de comunidad no está disponible.")
		return
	}
	org, good := a.orgForDefaults(w, r, c)
	if !good {
		return
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "people_only", "Poner límites y moderar es de personas. Un agente puede leerlos y pedírselo a quien responde por él.")
		return
	}
	var in openCapsIn
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	caps, err := a.com.Com.OrgOpenCapsOf(ctx, org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los topes.")
		return
	}
	for _, f := range []struct {
		in *int
		to *int
	}{{in.Issues, &caps.Issues}, {in.Proposals, &caps.Proposals}, {in.Discussions, &caps.Discussions}} {
		if f.in != nil {
			*f.to = *f.in
		}
	}
	if err := a.com.Com.SetOrgOpenCaps(ctx, org.ID, u, caps); err != nil {
		if community.IsUser(err) {
			for _, f := range []struct {
				name string
				in   *int
			}{{"issues", in.Issues}, {"proposals", in.Proposals}, {"discussions", in.Discussions}} {
				if f.in != nil && (*f.in < 0 || *f.in > community.MaxOpenCap) {
					err = campoerr.Con(err, campoerr.Dato{Field: f.name, Expected: "0 para quitar el tope", Max: community.MaxOpenCap})
					break
				}
			}
			failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
			return
		}
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron guardar los topes.")
		return
	}
	a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: "moderation.org.open_caps.set", ResourceKind: "organization", ResourceID: org.ID.String(), IP: c.ip,
		Detail: map[string]any{"issues": caps.Issues, "propuestas": caps.Proposals, "discusiones": caps.Discussions, "origen": "api"}}.By(c.actor))
	ok(w, openCapsOut(caps))
}
