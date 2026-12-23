package api

// Cuando una política de la organización deja fuera a quien llama (redes, dos pasos, aprobación de aplicaciones, días de las
// credenciales), allí cuenta como nadie y el «no» sale como «no existe» o como falta de rol. Aquí se le pone qué pasó y el paso
// siguiente. No cambia ninguna puerta, estado ni código: solo el texto y `error.details`. Se decide por la organización de la
// dirección y nunca por el proyecto (uno privado y uno que no existe contestan igual), y solo a quien ya es de ella y con un
// token que llega allí.

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/store"
)

// policyDetails es `error.details` de un «no» por una política de la organización.
type policyDetails struct {
	Reason       string `json:"reason"` // org_policy
	Policy       string `json:"policy"` // network | strong_auth | app_approval | token_age | sso | token_cut
	Organization string `json:"organization"`
	How          string `json:"how"`
}

// rememberPolicy deja en la respuesta cómo mirar la política si el «no» acaba siendo un 404, y cómo preguntar si acaba siendo
// algo que decide una persona (errores_accionables.go).
func (a *API) rememberPolicy(w http.ResponseWriter, r *http.Request, c caller) {
	if b, ok := w.(*bufWriter); ok {
		b.policy = func() (string, *policyDetails) { return a.orgPolicy(r, c) }
		b.ask = func() *askHow { return a.askFor(r, c) }
	}
}

// policyFor cambia el «no está» de un proyecto u organización por el motivo, si es una política la que deja fuera.
func policyFor(w http.ResponseWriter, msg string) (string, *policyDetails) {
	b, ok := w.(*bufWriter)
	if !ok || b.policy == nil || msg != msgNoProject && msg != msgNoOrg {
		return msg, nil
	}
	what, d := b.policy()
	if d == nil {
		return msg, nil
	}
	return msg + " " + what + " " + d.How, d
}

// orgPolicy dice qué política de la organización de la dirección deja hoy fuera a quien llama; d nil: ninguna que contarle.
// Sin poder comprobarlo no se añade nada: el «no» sale como siempre.
func (a *API) orgPolicy(r *http.Request, c caller) (string, *policyDetails) {
	slug := r.PathValue("org")
	if c.token == nil || slug == "" || c.actor.IsAnonymous() {
		return "", nil
	}
	ctx := r.Context()
	org, err := a.d.Q.GetOrgBySlug(ctx, slug)
	if err != nil || !a.tokenReaches(ctx, c.actor.Token, org.ID) {
		return "", nil
	}
	web := strings.TrimRight(a.d.BaseURL, "/")
	agent := c.actor.Kind == "agent"
	name := "La organización «" + org.Slug + "»"
	no := func(policy, what, how string) (string, *policyDetails) {
		return what, &policyDetails{Reason: "org_policy", Policy: policy, Organization: org.Slug, How: how}
	}

	// Redes: decidir apunta el recorte, y solo se apunta a quien tiene con qué entrar.
	if _, err := a.d.Authz.Decide(ctx, c.actor, authz.OrgRead, authz.OrgRes(org.ID)); err != nil {
		return "", nil
	}
	if slices.ContainsFunc(authz.Rejections(ctx), func(x authz.Rejection) bool { return x.Org == org.ID }) {
		from := "la dirección desde la que llamas"
		if addr := authz.ParseClientAddr(c.ip); addr.IsValid() {
			from = "tu dirección, " + addr.String() + ","
		}
		return no("network", name+" solo admite el acceso desde sus redes, y "+from+" no está en ellas.",
			"Llama desde una de esas redes (por ejemplo, con la VPN de la empresa) o pide a un dueño que añada la tuya en "+
				web+"/orgs/"+url.PathEscape(org.Slug)+"/redes. El token que tienes vale igual.")
	}

	blocked, err := a.d.Authz.StrongAuthBlocked(ctx, c.actor, org.ID)
	if err != nil {
		return "", nil
	}
	if blocked {
		if agent {
			return no("strong_auth", name+" exige verificación en dos pasos o una passkey, y quien responde por ti no tiene ninguna.",
				"La activa esa persona en "+web+"/ajustes/seguridad: díselo a quien te lanzó. Tu token vuelve a valer sin cambiarlo.")
		}
		return no("strong_auth", name+" exige verificación en dos pasos o una passkey, y tu cuenta no tiene ninguna.",
			"Actívala en "+web+"/ajustes/seguridad. El mismo token vuelve a valer.")
	}

	// Lo que queda también alcanza a quien no es de la organización: solo se cuenta a sus miembros.
	mine, err := a.d.Q.ListOrgsForUser(ctx, c.actor.ID)
	if err != nil || !slices.ContainsFunc(mine, func(o store.ListOrgsForUserRow) bool { return o.ID == org.ID }) {
		return "", nil
	}
	if c.token.App != uuid.Nil && c.actor.Token.DenyOrgs[org.ID] {
		return no("app_approval", name+" exige que un dueño apruebe las aplicaciones de terceros, y esta no está aprobada o un dueño la quitó.",
			"La aprueba un dueño en "+web+"/orgs/"+url.PathEscape(org.Slug)+"/aplicaciones; hasta entonces la aplicación no entra allí.")
	}
	why, err := a.d.Authz.Shuts(ctx, c.actor, org.ID)
	if err != nil || why != authz.TokenTooLongReason {
		return "", nil
	}
	how := "Crea uno más corto en " + web + "/ajustes/tokens (con «jh», «jh entrar» otra vez)."
	if agent {
		how = "Quien responde por ti crea uno más corto en " + web + "/ajustes/agentes: pídeselo."
	}
	return no("token_age", name+" admite credenciales de menos días que este token.", how)
}

// tokenReaches dice si un token limitado llega a algo de la organización. A una aplicación que la persona no autorizó allí no
// se le cuenta nada de ella.
func (a *API) tokenReaches(ctx context.Context, t *authz.TokenScope, org uuid.UUID) bool {
	if !t.ListsProjects() {
		return true
	}
	if _, capped := t.Ceilings[org]; capped || t.OrgIDs[org] {
		return true
	}
	for _, ids := range []map[uuid.UUID]bool{t.ProjectIDs, t.Only} {
		for id := range ids {
			if p, err := a.d.Q.GetProjectByID(ctx, id); err == nil && p.OrgID == org {
				return true
			}
		}
	}
	return false
}
