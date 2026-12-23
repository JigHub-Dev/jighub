package api

// Ofrecerse a ayudar (community/ofrecimientos.go). Quien puede leer y comentar un proyecto que busca ayuda se ofrece y lo retira;
// quien mantiene ve la lista y contesta, y aceptar o rechazar es de una persona. Ninguna de estas rutas da permisos ni roles.

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

const (
	helpOffersPath   = "/help-offers"
	helpWantedPath   = "/help-wanted"
	helpReplyPath    = "/help-offers/{id}/reply"
	helpDecisionPath = "/help-offers/{id}/decision"
)

type helpOfferJSON struct {
	ID          string     `json:"id"`
	By          string     `json:"by"`
	Kind        string     `json:"kind"` // person o agent
	Responsible string     `json:"responsible,omitempty"`
	Area        string     `json:"area,omitempty"`
	Issue       int        `json:"issue,omitempty"`
	Text        string     `json:"text"`
	Status      string     `json:"status"` // pendiente, aceptada, rechazada o retirada
	Reply       string     `json:"reply,omitempty"`
	RepliedBy   string     `json:"replied_by,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
	RepliedAt   *time.Time `json:"replied_at,omitempty"`
	DecidedAt   *time.Time `json:"decided_at,omitempty"`
	Hidden      bool       `json:"hidden,omitempty"` // lo ocultó quien modera
}

type helpOffersJSON struct {
	Wanted bool            `json:"wanted"`
	Mine   *helpOfferJSON  `json:"mine,omitempty"`
	Offers []helpOfferJSON `json:"offers,omitempty"` // solo para quien mantiene el proyecto
	URL    string          `json:"url"`
}

type helpAskJSON struct {
	Wanted bool `json:"wanted"`
}

type helpOfferIn struct {
	Text  string `json:"text"`
	Area  string `json:"area,omitempty"`
	Issue int    `json:"issue,omitempty"`
}

type helpReplyIn struct {
	Text string `json:"text"`
}

type helpDecisionIn struct {
	Decision string `json:"decision"` // aceptar o rechazar
	Text     string `json:"text,omitempty"`
}

func (a *API) registerHelpOffers() {
	a.handle("GET "+projectGroup+helpOffersPath, a.need(a.helpOfferList))
	a.handle("POST "+projectGroup+helpOffersPath, a.need(a.helpOfferCreate))
	a.handle("DELETE "+projectGroup+helpOffersPath, a.need(a.helpOfferWithdraw))
	a.handle("PUT "+projectGroup+helpWantedPath, a.need(a.helpAskChange))
	a.handle("POST "+projectGroup+helpReplyPath, a.need(a.helpOfferReply))
	a.handle("POST "+projectGroup+helpDecisionPath, a.need(a.helpOfferDecide))
}

func init() {
	docs["GET "+projectGroup+helpOffersPath] = opDoc{Tag: tCommunity, Summary: "Ofrecimientos de ayuda de un proyecto", Perm: authz.ProjectRead, Resp: helpOffersJSON{},
		Desc: "`wanted` dice si el proyecto marcó que busca ayuda; `mine`, tu ofrecimiento (o el de tus agentes); `offers`, la lista entera, solo si puedes cambiar los ajustes del proyecto."}
	docs["POST "+projectGroup+helpOffersPath] = opDoc{Tag: tCommunity, Summary: "Ofrecerse a ayudar en un proyecto", Perm: authz.ProjectComment, Body: helpOfferIn{}, Resp: helpOfferJSON{},
		Desc: "Solo si el proyecto marcó que busca ayuda. `text` hasta 500 caracteres; `area` e `issue` son opcionales. No da ningún permiso. Uno abierto por cuenta (la persona con sus agentes) y proyecto, 5 sin contestar y 10 al día. 409 `help_off`, `help_open`, `help_limit` o `help_own_project`; 403 si el proyecto te bloqueó o limitó la participación."}
	docs["DELETE "+projectGroup+helpOffersPath] = opDoc{Tag: tCommunity, Summary: "Retirar tu ofrecimiento de ayuda", Perm: authz.ProjectComment, NoContent: true,
		Desc: "Retira el que está abierto. Un agente solo el suyo; una persona también los de sus agentes. 404 si no hay ninguno."}
	docs["PUT "+projectGroup+helpWantedPath] = opDoc{Tag: tCommunity, Summary: "Marcar que el proyecto busca ayuda", Perm: authz.ProjectSettings, Body: helpAskJSON{}, Resp: helpAskJSON{},
		Desc: "Apagado de origen. Mientras está apagado nadie puede ofrecerse; lo ya enviado se conserva."}
	docs["POST "+projectGroup+helpReplyPath] = opDoc{Tag: tCommunity, Summary: "Contestar un ofrecimiento de ayuda", Perm: authz.ProjectSettings, Body: helpReplyIn{}, Resp: helpOfferJSON{},
		Desc: "Deja la respuesta sin decidir nada. 404 si ya no está abierto."}
	docs["POST "+projectGroup+helpDecisionPath] = opDoc{Tag: tCommunity, Summary: "Aceptar o rechazar un ofrecimiento de ayuda", Perm: authz.ProjectSettings, Body: helpDecisionIn{}, Resp: helpOfferJSON{},
		Desc: "Solo una persona: a un agente se le contesta 403. Aceptar no da acceso a nada; después se invita a la persona desde los ajustes de acceso del proyecto."}
}

func helpOfferID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe ese ofrecimiento.")
		return uuid.Nil, false
	}
	return id, true
}

func helpOfferOut(o community.HelpOffer) helpOfferJSON {
	kind := "person"
	if o.Agent {
		kind = "agent"
	}
	return helpOfferJSON{ID: o.ID.String(), By: o.Handle, Kind: kind, Responsible: o.Responsible, Area: o.Area, Issue: o.Issue, Text: o.Text,
		Status: o.Status, Reply: o.Reply, RepliedBy: o.RepliedBy, CreatedAt: o.CreatedAt, RepliedAt: o.RepliedAt, DecidedAt: o.DecidedAt, Hidden: o.Hidden}
}

func (a *API) failHelpOffer(w http.ResponseWriter, err error) {
	switch code := community.GateCode(err); code {
	case community.CodeHelpOff, community.CodeHelpOpen, community.CodeHelpLimit, community.CodeHelpOwn:
		fail(w, http.StatusConflict, code, err.Error())
	default:
		if errors.Is(err, community.ErrNoHelpOffer) || errors.Is(err, community.ErrNotFound) {
			fail(w, http.StatusNotFound, "not_found", err.Error())
			return
		}
		a.failCommunity(w, err)
	}
}

// helpOfferCtx es lo común de las rutas: la comunidad, el proyecto que quien llama lee, su cuenta y el permiso act.
func (a *API) helpOfferCtx(w http.ResponseWriter, r *http.Request, c caller, act authz.Action) (*community.Service, store.Organization, store.Project, store.User, bool) {
	var (
		org store.Organization
		p   store.Project
		u   store.User
	)
	com, good := a.community(w)
	if !good {
		return nil, org, p, u, false
	}
	org, p, _, good = a.projectFor(w, r, c)
	if !good {
		return nil, org, p, u, false
	}
	if !a.can(r.Context(), c, act, p) {
		a.deny(w, r, c, act, "project", p.ID.String())
		return nil, org, p, u, false
	}
	got, good := a.claimUser(r.Context(), w, c)
	if !good || got == nil {
		return nil, org, p, u, false
	}
	return com, org, p, *got, true
}

func (a *API) helpOfferLog(r *http.Request, c caller, org store.Organization, p store.Project, action string) {
	a.au.Log(r.Context(), audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "project", ResourceID: p.ID.String(), IP: c.ip,
		Detail: map[string]any{"origen": "api"}}.By(c.actor))
}

func (a *API) helpOfferList(w http.ResponseWriter, r *http.Request, c caller) {
	com, org, p, u, good := a.helpOfferCtx(w, r, c, authz.ProjectRead)
	if !good {
		return
	}
	ctx := r.Context()
	wanted, err := com.AsksForHelp(ctx, p)
	if err != nil {
		a.failHelpOffer(w, err)
		return
	}
	out := helpOffersJSON{Wanted: wanted, URL: a.webURL("/" + org.Slug + "/" + p.Slug + "/ofrecimientos")}
	mine, err := com.MyHelpOffer(ctx, p, u)
	if err != nil {
		a.failHelpOffer(w, err)
		return
	}
	if mine != nil {
		j := helpOfferOut(*mine)
		out.Mine = &j
	}
	if a.can(ctx, c, authz.ProjectSettings, p) {
		list, err := com.HelpOffers(ctx, p, u)
		if err != nil {
			a.failHelpOffer(w, err)
			return
		}
		for _, o := range list {
			if o.Hidden { // lo oculto se mira y se restaura en la web
				continue
			}
			out.Offers = append(out.Offers, helpOfferOut(o))
		}
	}
	ok(w, out)
}

func (a *API) helpOfferCreate(w http.ResponseWriter, r *http.Request, c caller) {
	com, org, p, u, good := a.helpOfferCtx(w, r, c, authz.ProjectComment)
	if !good {
		return
	}
	var in helpOfferIn
	if !readStrict(w, r, &in) {
		return
	}
	r, good = a.gateWrite(w, r, c, p, community.ActComment)
	if !good {
		return
	}
	o, err := com.OfferHelp(r.Context(), p, u, community.HelpOfferInput{Area: in.Area, Issue: in.Issue, Text: in.Text})
	if err != nil {
		a.failHelpOffer(w, err)
		return
	}
	a.helpOfferLog(r, c, org, p, "project.help.offer")
	ok(w, helpOfferOut(o))
}

func (a *API) helpOfferWithdraw(w http.ResponseWriter, r *http.Request, c caller) {
	com, org, p, u, good := a.helpOfferCtx(w, r, c, authz.ProjectComment)
	if !good {
		return
	}
	if err := com.WithdrawHelp(r.Context(), p, u); err != nil {
		a.failHelpOffer(w, err)
		return
	}
	a.helpOfferLog(r, c, org, p, "project.help.withdraw")
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) helpAskChange(w http.ResponseWriter, r *http.Request, c caller) {
	com, org, p, u, good := a.helpOfferCtx(w, r, c, authz.ProjectSettings)
	if !good {
		return
	}
	var in helpAskJSON
	if !readStrict(w, r, &in) {
		return
	}
	if err := com.SetAsksForHelp(r.Context(), p, u, in.Wanted); err != nil {
		a.failHelpOffer(w, err)
		return
	}
	a.helpOfferLog(r, c, org, p, "project.help.wanted")
	ok(w, in)
}

func (a *API) helpOfferReply(w http.ResponseWriter, r *http.Request, c caller) {
	com, org, p, u, good := a.helpOfferCtx(w, r, c, authz.ProjectSettings)
	if !good {
		return
	}
	id, good := helpOfferID(w, r)
	if !good {
		return
	}
	var in helpReplyIn
	if !readStrict(w, r, &in) {
		return
	}
	o, err := com.ReplyHelp(r.Context(), p, u, id, in.Text, "")
	if err != nil {
		a.failHelpOffer(w, err)
		return
	}
	a.helpOfferLog(r, c, org, p, "project.help.reply")
	ok(w, helpOfferOut(o))
}

func (a *API) helpOfferDecide(w http.ResponseWriter, r *http.Request, c caller) {
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "people_only", "Aceptar o rechazar un ofrecimiento es de personas. Un agente puede contestarlo y pedírselo a quien responde por él.")
		return
	}
	com, org, p, u, good := a.helpOfferCtx(w, r, c, authz.ProjectSettings)
	if !good {
		return
	}
	id, good := helpOfferID(w, r)
	if !good {
		return
	}
	var in helpDecisionIn
	if !readStrict(w, r, &in) {
		return
	}
	action := ""
	switch in.Decision {
	case community.HelpAccept:
		action = "project.help.accept"
	case community.HelpReject:
		action = "project.help.reject"
	default:
		fail(w, http.StatusUnprocessableEntity, "invalid", "La decisión es aceptar o rechazar.")
		return
	}
	o, err := com.ReplyHelp(r.Context(), p, u, id, in.Text, in.Decision)
	if err != nil {
		a.failHelpOffer(w, err)
		return
	}
	a.helpOfferLog(r, c, org, p, action)
	ok(w, helpOfferOut(o))
}
