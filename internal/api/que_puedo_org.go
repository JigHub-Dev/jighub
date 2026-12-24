package api

// «Qué puedo hacer aquí» en una organización, y lo que comparte con el de un proyecto: el porqué de cada «no» y a quién
// pedírselo. No decide nada: pregunta a authz con el token de quien llama. A quien no ve la organización se le contesta lo
// mismo que si no existiera.

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

const orgHereRoute = "GET /api/v1/orgs/{org}/what-can-i-do"

const hereBoardsLabel = "Cambiar los tableros de la organización"

// hereOwners es cuántos dueños se nombran; todos, en GET /orgs/{org}/members?role=owner.
const hereOwners = 10

type orgHereJSON struct {
	Org    string           `json:"org"`
	Role   string           `json:"role,omitempty"`
	You    *hereYouJSON     `json:"you,omitempty"`
	Can    []hereActionJSON `json:"can"`
	Cannot []hereDeniedJSON `json:"cannot"`
	// Owners son las personas dueñas: a quien pedir un rol.
	Owners     []string `json:"org_owners"`
	PeopleOnly []string `json:"people_only"`
}

func init() {
	docs[orgHereRoute] = opDoc{Tag: tOrgs, Summary: "Qué puedo hacer en la organización", Perm: authz.OrgRead, Resp: orgHereJSON{},
		Desc: "Tu rol, qué puedes y qué no con este token, por qué no (`reason`), cómo se consigue (`how`) y quién son las personas dueñas. Solo para quien es de la organización; a los demás se les contesta como si no existiera. No da permisos: cuenta los que hay. El de un proyecto es `GET /projects/{org}/{project}/what-can-i-do`."}
}

func (a *API) registerHereOrg() { a.handle(orgHereRoute, a.need(a.whatCanIDoInOrg)) }

func (a *API) whatCanIDoInOrg(w http.ResponseWriter, r *http.Request, c caller) {
	// Que al token le falte org.read depende solo del token: se puede decir sin mirar si la organización existe.
	if !c.actor.Token.Carries(authz.OrgRead) {
		a.deny(w, r, c, authz.OrgRead, "org", r.PathValue("org"))
		return
	}
	org, good := a.readableOrg(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	res := authz.OrgRes(org.ID)
	out := orgHereJSON{Org: org.Slug, Can: []hereActionJSON{}, Cannot: []hereDeniedJSON{}, Owners: a.orgOwners(ctx, c, org), PeopleOnly: []string{}}
	if role, err := a.d.Authz.OrgRole(ctx, c.actor, org.ID); err == nil {
		out.Role = string(role)
	}
	you, _, err := a.hereYou(ctx, c)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	out.You = you
	for _, act := range authz.OrgActions() {
		if authz.NeedsOf(act).HumanOnly && !authz.IsTokenMarked(authz.TokenPermission(act)) {
			out.PeopleOnly = append(out.PeopleOnly, authz.ActionLabel(act))
		}
		// Cambiar tableros pide org.project.create, pero sin la política de quién crea proyectos ni la de quién los registra
		// (boards.Access.CanEdit): se dice aparte, porque lo de «crear proyectos» puede salir negado.
		if act == authz.OrgProjectCreate && a.d.Authz.Can(authz.ForBoards(ctx), c.actor, act, res) {
			out.Can = append(out.Can, hereActionJSON{Permission: string(act), Label: hereBoardsLabel})
		}
		d := hereDeniedJSON{Permission: string(act), Label: authz.ActionLabel(act)}
		switch {
		case !a.d.Authz.Can(ctx, c.actor, act, res):
			why, short := a.whyNot(ctx, c, act, res)
			d.Reason, d.How, d.NeedsRole = why.Reason, why.How, short
		// Registrar un proyecto de jig pide además la administración de la instalación (projectCreate).
		case act == authz.OrgProjectCreate && !c.actor.Admin:
			d.Label, d.Reason, d.How = "Registrar un proyecto que ya está en jig", "instance_admin", accounts.RegisterOnlyAdmin
		default:
			out.Can = append(out.Can, hereActionJSON{Permission: string(act), Label: d.Label})
			continue
		}
		out.Cannot = append(out.Cannot, d)
	}
	ok(w, out)
}

// hereYou dice quién eres, con el permiso que lo dice GET /user; la cuenta vuelve aunque no lo tengas.
func (a *API) hereYou(ctx context.Context, c caller) (*hereYouJSON, *store.User, error) {
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		return nil, nil, err
	}
	if !a.d.Authz.Can(ctx, c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		return nil, &u, nil
	}
	you := &hereYouJSON{Handle: u.Handle, Kind: u.Kind}
	if u.ResponsibleUserID != nil {
		if ru, err := a.d.Q.GetUser(ctx, *u.ResponsibleUserID); err == nil {
			you.Responsible = ru.Handle
		}
	} else if u.ResponsibleOrgID != nil {
		if ro, err := a.d.Q.GetOrg(ctx, *u.ResponsibleOrgID); err == nil {
			you.Responsible = ro.Slug
		}
	}
	return you, &u, nil
}

// orgOwners nombra a las personas dueñas solo a quien ya puede ver los miembros (el permiso de GET /orgs/{org}/members).
func (a *API) orgOwners(ctx context.Context, c caller, org store.Organization) []string {
	out := []string{}
	if !a.d.Authz.Can(ctx, c.actor, authz.OrgRead, authz.OrgRes(org.ID)) {
		return out
	}
	rows, err := a.d.Q.ListOrgMembers(ctx, org.ID)
	if err != nil {
		return out
	}
	for _, m := range rows {
		if !m.DisabledAt.Valid && m.Kind != "agent" && authz.Role(m.Role) == authz.RoleOwner {
			out = append(out, m.Handle)
		}
	}
	slices.Sort(out)
	return out[:min(len(out), hereOwners)]
}

// whyNot explica un «no» que authz ya dio: lo de un 403 (denialOf) corregido con la razón de Decide, que sabe de frenos y de
// tokens limitados. short es el rol que además le falta a la cuenta, o vacío.
func (a *API) whyNot(ctx context.Context, c caller, act authz.Action, res authz.Resource) (d denial, short string) {
	_, d = a.denialOf(c, act)
	got, err := a.d.Authz.Decide(ctx, c.actor, act, res)
	if err != nil || got.Allowed {
		return d, ""
	}
	if got.Reason == authz.OwnersCreateProjectsReason { // privilegios de los miembros: no lo arregla un rol ni un token
		d.Reason, d.How = "org_policy", "En esta organización solo sus dueños crean proyectos: pídeselo a uno. GET /api/v1/orgs/{org}/member-privileges dice lo demás."
		return d, ""
	}
	if brake := got.Brake(); brake != "" {
		first, size := utf8.DecodeRuneInString(brake)
		d.Reason, d.How = "blocked", strings.TrimSpace(string(unicode.ToUpper(first))+brake[size:]+". "+authz.WhoLifts(brake))
		return d, ""
	}
	if got.OutOfTokenScope() && d.Reason == "role" && c.actor.Token.Carries(act) {
		d.Reason, d.How = "token_scope", "Tu token lleva el permiso, pero está limitado y no llega aquí (GET /api/v1/user dice a qué). Hace falta otro token que lo incluya."
		return d, ""
	}
	short = a.shortOfRole(ctx, c, act, res)
	if short != "" && d.Reason == "role" && res.Kind == authz.KindProject { // permiso_base.go
		if why := a.baseCap(ctx, c, res.OrgID, res.Visibility, authz.Role(short)); why != "" {
			d.Reason, d.How = "org_policy", why
			return d, short
		}
	}
	if short != "" && d.Reason == "token_permission" {
		who := "quien es dueño del proyecto"
		if res.Kind == authz.KindOrg || authz.NeedsOf(act).OrgOwner {
			who = "un dueño de la organización"
		}
		d.How += " Además, a tu cuenta le falta el rol «" + authz.Role(short).Label() + "» o más: lo cambia " + who + "."
	}
	if short != "" && d.Reason == "role" {
		d.How = "Hace falta el rol «" + authz.Role(short).Label() + "» o más. " + d.How
	}
	return d, short
}

// shortOfRole es el rol que pide la acción si a la cuenta, quitando los límites del token, tampoco le alcanza.
func (a *API) shortOfRole(ctx context.Context, c caller, act authz.Action, res authz.Resource) string {
	need := authz.NeedsOf(act).Role
	if need == authz.RoleNone || c.actor.IsAnonymous() || act == authz.ProjectCreate && !c.actor.IsHuman() {
		return ""
	}
	var role authz.Role
	var err error
	if res.Kind == authz.KindOrg {
		role, err = a.d.Authz.OrgRole(ctx, c.actor, res.OrgID)
	} else {
		role, err = a.d.Authz.ProjectRole(ctx, c.actor, res)
	}
	if err != nil || role.AtLeast(need) {
		return ""
	}
	// Un cargo o un rol propio pueden darla sin el rango.
	if c.actor.IsHuman() {
		bare := c.actor
		bare.Token = nil
		if a.d.Authz.Can(ctx, bare, act, res) {
			return ""
		}
	} else if held, err := a.d.Authz.Holds(ctx, c.actor, act, res); err == nil && held {
		return ""
	}
	return string(need)
}
