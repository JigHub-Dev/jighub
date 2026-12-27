package api

// La cola de lo que llega de fuera (community/outside.go): lo abierto por cuentas sin rol, para revisarlo y cerrarlo de una vez.
// Es triaje: pide project.land y cada cosa se cierra con su regla (la discusión de otra persona solo la cierra quien modera).
//
//	GET  /api/v1/projects/{org}/{project}/outside
//	POST /api/v1/projects/{org}/{project}/outside/close  {"issues":[3],"discussions":[],"proposals":[7],"reason":"not_planned"}

import (
	"net/http"
	"strconv"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/proposals"
)

const outsidePath = "/outside"

type outsideItemJSON struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Author    string    `json:"author"`
	Agent     bool      `json:"agent"`
	CreatedAt time.Time `json:"created_at"`
}

type fromOutsideJSON struct {
	Issues      []outsideItemJSON `json:"issues"`
	Discussions []outsideItemJSON `json:"discussions"`
	Proposals   []outsideItemJSON `json:"proposals"`
	More        bool              `json:"more"` // hay más abiertas de las que se miran
}

type outsideCloseIn struct {
	Issues      []int  `json:"issues,omitempty"`
	Discussions []int  `json:"discussions,omitempty"`
	Proposals   []int  `json:"proposals,omitempty"`
	Reason      string `json:"reason,omitempty"` // not_planned (por defecto) | resolved
}

type outsideDoneJSON struct {
	Issues      []int `json:"issues"`
	Discussions []int `json:"discussions"`
	Proposals   []int `json:"proposals"`
}

type outsideFailureJSON struct {
	Kind    string `json:"kind"` // issue | discussion | proposal
	Number  int    `json:"number"`
	Message string `json:"message"`
}

type outsideCloseOut struct {
	Closed outsideDoneJSON      `json:"closed"`
	Failed []outsideFailureJSON `json:"failed"`
}

func (a *API) registerOutside() {
	a.handle("GET "+projectGroup+outsidePath, a.need(a.outsideList))
	a.handle("POST "+projectGroup+outsidePath+"/close", a.need(a.outsideClose))
}

func init() {
	docs["GET "+projectGroup+outsidePath] = opDoc{Tag: tCommunity, Summary: "Lo abierto por cuentas de fuera", Perm: authz.ProjectLand, Resp: fromOutsideJSON{},
		Desc: "Issues, discusiones y propuestas abiertos por cuentas sin rol en el proyecto, lo más reciente primero, para revisarlos de una vez."}
	docs["POST "+projectGroup+outsidePath+"/close"] = opDoc{Tag: tCommunity, Summary: "Cerrar de una vez lo que llegó de fuera", Perm: authz.ProjectLand, Body: outsideCloseIn{}, Resp: outsideCloseOut{},
		Desc: "Cierra con motivo (`not_planned` por defecto, o `resolved`) lo que se indique de la cola de `GET …/outside`; hasta 100 a la vez. Lo que no está en la cola no se toca. Cada cosa sigue su regla: la discusión de otra persona solo la cierra quien modera (una persona que mantiene). Lo que no se pudo va en `failed`."}
}

func outsideItems(in []community.OutsideItem) []outsideItemJSON {
	out := make([]outsideItemJSON, len(in))
	for i, x := range in {
		out[i] = outsideItemJSON{Number: x.Number, Title: x.Title, Author: x.Author, Agent: x.Agent, CreatedAt: x.CreatedAt.UTC()}
	}
	return out
}

func (a *API) outsideList(w http.ResponseWriter, r *http.Request, c caller) {
	if a.com.Com == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La capa de comunidad no está disponible.")
		return
	}
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	if !a.can(ctx, c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	q, err := a.com.Com.Outside(ctx, p)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cola.")
		return
	}
	ok(w, fromOutsideJSON{Issues: outsideItems(q.Issues), Discussions: outsideItems(q.Discussions), Proposals: outsideItems(q.Proposals), More: q.More})
}

func (a *API) outsideClose(w http.ResponseWriter, r *http.Request, c caller) {
	if a.com.Com == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La capa de comunidad no está disponible.")
		return
	}
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	var in outsideCloseIn
	if !readJSON(w, r, &in) {
		return
	}
	total := len(in.Issues) + len(in.Discussions) + len(in.Proposals)
	if total == 0 || total > community.MaxOutsideClose {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Entre issues, discussions y proposals van de 1 a "+strconv.Itoa(community.MaxOutsideClose)+" números.")
		return
	}
	issueReason, talkReason, note := issues.NotPlanned, community.CloseOutdated, "Cerrada al revisar lo que llega de fuera: no se va a hacer."
	switch in.Reason {
	case "", issues.NotPlanned:
	case issues.Resolved:
		issueReason, talkReason, note = issues.Resolved, community.CloseResolved, "Cerrada al revisar lo que llega de fuera: ya está resuelto."
	default:
		fail(w, http.StatusUnprocessableEntity, "invalid", "reason es not_planned o resolved.")
		return
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
		return
	}
	ctx := r.Context()
	queue, err := a.com.Com.Outside(ctx, p)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cola.")
		return
	}
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	out := outsideCloseOut{Closed: outsideDoneJSON{Issues: []int{}, Discussions: []int{}, Proposals: []int{}}, Failed: []outsideFailureJSON{}}
	run := func(kind string, numbers []int, list []community.OutsideItem, done *[]int, closeOne func(int) string) {
		for _, n := range numbers {
			why := "No está en la cola de lo de fuera."
			if queue.Has(list, n) {
				why = closeOne(n)
			}
			if why != "" {
				out.Failed = append(out.Failed, outsideFailureJSON{Kind: kind, Number: n, Message: said(w, why)})
				continue
			}
			*done = append(*done, n)
		}
	}
	run("issue", in.Issues, queue.Issues, &out.Closed.Issues, func(n int) string {
		if a.iss.Issues == nil {
			return "Los issues no están disponibles."
		}
		if err := a.iss.Issues.Close(conv.WithModerator(ctx), cp, n, c.convActor(), issueReason, 0); err != nil {
			return a.issueBulkFailure(n, err).Message
		}
		return ""
	})
	moderator := a.discussionModerator(ctx, c, p)
	run("discussion", in.Discussions, queue.Discussions, &out.Closed.Discussions, func(n int) string {
		if !moderator {
			return "Cerrar la discusión de otra persona es de quien modera el proyecto."
		}
		if err := a.com.Com.CloseOutsideDiscussion(ctx, p, c.actor.ID, n, talkReason); err != nil {
			if community.IsUser(err) {
				return err.Error()
			}
			return "No se pudo cerrar."
		}
		if a.iss.Conv != nil {
			a.iss.Conv.Announce(ctx, conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(n)}, c.convActor(), conv.OccurredDiscussionClosed)
		}
		return ""
	})
	mayPropose := a.can(ctx, c, authz.ProjectPropose, p) && a.d.Authz.Can(ctx, c.actor, authz.ProjectLand, authz.ProjectRes(p))
	run("proposal", in.Proposals, queue.Proposals, &out.Closed.Proposals, func(n int) string {
		if a.prop.Props == nil || !mayPropose {
			return "Sin permiso para cerrar propuestas de otra persona."
		}
		if err := a.prop.Props.Close(ctx, p, u, n, proposals.ReasonManual, note); err != nil {
			if proposals.IsUserError(err) {
				return err.Error()
			}
			return "No se pudo cerrar."
		}
		return ""
	})
	if len(out.Closed.Issues)+len(out.Closed.Discussions)+len(out.Closed.Proposals) > 0 {
		a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: "moderation.outside.close", ResourceKind: "project", ResourceID: p.ID.String(), IP: c.ip,
			Detail: map[string]any{"issues": len(out.Closed.Issues), "discusiones": len(out.Closed.Discussions), "propuestas": len(out.Closed.Proposals), "motivo": issueReason, "origen": "api"}}.By(c.actor))
	}
	ok(w, out)
}
