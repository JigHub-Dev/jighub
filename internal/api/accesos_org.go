package api

// Los tokens, sesiones y políticas de CI que alcanzan una organización, y quitarle a uno el acceso solo a ella
// (internal/tokens/accesos_org.go).
//
//	GET    /api/v1/orgs/{org}/token-access
//	DELETE /api/v1/orgs/{org}/token-access/{id}
//	POST   /api/v1/orgs/{org}/token-access/{id}/approve

import (
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/tokens"
)

const orgAccessRoute = "/api/v1/orgs/{org}/token-access"

func (a *API) registerOrgTokenAccess() {
	a.handle("GET "+orgAccessRoute, a.need(a.orgTokenAccess))
	a.handle("DELETE "+orgAccessRoute+"/{id}", a.need(a.orgTokenAccessCut))
	a.handle("POST "+orgAccessRoute+"/{id}/approve", a.need(a.orgTokenAccessApprove))
}

type orgAccessJSON struct {
	Data []tokens.OrgAccess `json:"data"`
	// Truncated: hay más; fíltrala con `account`.
	Truncated bool `json:"truncated"`
	// ApprovalRequired: la organización exige aprobar los accesos nuevos antes de que entren. Se enciende en la web.
	ApprovalRequired bool `json:"approval_required"`
	// AgentMaxRole: hasta qué rol llegan aquí los agentes; vacío, sin tope. Se pone en la web.
	AgentMaxRole string `json:"agent_max_role,omitempty"`
}

func init() {
	docs["GET "+orgAccessRoute] = opDoc{Tag: tOrgs, Summary: "Accesos que alcanzan la organización", Perm: authz.OrgAccessReview, Resp: orgAccessJSON{},
		Query: []Param{{Name: "account", In: "query", Type: "string", Desc: "Solo los de esa cuenta."},
			{Name: "kind", In: "query", Type: "string", Enum: []string{"person", "agent"}, Desc: "Solo personas o solo agentes."},
			{Name: "pending", In: "query", Type: "boolean", Desc: "Solo los que esperan aprobación."}},
		Desc: "Tokens, sesiones de aplicación y políticas de CI vivos, de personas y de agentes, cuyo alcance incluye la organización. " +
			"Solo sus dueños. De otras organizaciones no sale nada."}
	docs["POST "+orgAccessRoute+"/{id}/approve"] = opDoc{Tag: tOrgs, Summary: "Aprobar un acceso que espera", Perm: authz.OrgAccessReview, NoContent: true, Status: http.StatusNoContent,
		Desc: "Deja entrar en la organización a un token, autorización, sesión o política de CI que esperaba aprobación. Solo una persona que sea dueña. Para rechazarlo, quítale el acceso. 404 si no espera."}
	docs["DELETE "+orgAccessRoute+"/{id}"] = opDoc{Tag: tOrgs, Summary: "Quitar a un acceso el acceso a la organización", Perm: authz.OrgAccessReview, NoContent: true, Status: http.StatusNoContent,
		Desc: "Solo corta en esta organización y no se deshace; en las demás sigue igual. Lo que `jig` ya tenía no se corta por organización: a un agente se le cortan en segundos todas sus credenciales de `jig` (con lo que le quede saca otras) y a una persona le caducan solas en 5 minutos como mucho. Solo una persona que sea dueña. 404 si no la alcanza."}
}

func (a *API) orgTokenAccess(w http.ResponseWriter, r *http.Request, c caller) {
	org, who, good := a.reviewedOrg(w, r, c)
	if !good || a.d.Tokens == nil {
		return
	}
	f := tokens.OrgAccessFilter{Account: strings.ToLower(strings.TrimPrefix(r.URL.Query().Get("account"), "@")),
		Pending: r.URL.Query().Get("pending") == "true"}
	switch r.URL.Query().Get("kind") {
	case "":
	case "person":
		f.Agents = new(bool)
	case "agent":
		agents := true
		f.Agents = &agents
	default:
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "`kind` es person o agent.", campoerr.Dato{Field: "kind", Allowed: []string{"person", "agent"}})
		return
	}
	list, truncated, err := a.d.Tokens.OrgReaching(r.Context(), who, org, f)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	if list == nil {
		list = []tokens.OrgAccess{}
	}
	since, err := a.d.Tokens.ApprovalSince(r.Context(), who, org)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	top, err := a.d.Tokens.AgentCeiling(r.Context(), who, org)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	ok(w, orgAccessJSON{Data: list, Truncated: truncated, ApprovalRequired: !since.IsZero(), AgentMaxRole: string(top)})
}

func (a *API) orgTokenAccessCut(w http.ResponseWriter, r *http.Request, c caller) {
	org, who, good := a.reviewedOrg(w, r, c)
	if !good || a.d.Tokens == nil {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		id = uuid.Nil // contesta lo mismo que un acceso que no está
	}
	if err := a.d.Tokens.CutOrgAccess(r.Context(), who, org, id); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) orgTokenAccessApprove(w http.ResponseWriter, r *http.Request, c caller) {
	org, who, good := a.reviewedOrg(w, r, c)
	if !good || a.d.Tokens == nil {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		id = uuid.Nil // contesta lo mismo que uno que no espera
	}
	if err := a.d.Tokens.ApproveOrgAccess(r.Context(), who, org, id); err != nil {
		a.failAccounts(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
