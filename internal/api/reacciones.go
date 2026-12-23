package api

// Reaccionar a un cambio, una propuesta o una discusión (y a sus comentarios), con las reglas de la web. Los issues y las
// versiones tienen sus rutas en issues_interaccion.go y versiones_social.go.
//
//	POST|DELETE /api/v1/projects/{org}/{project}/changes/{tx}/reactions
//	POST|DELETE /api/v1/projects/{org}/{project}/proposals/{number}/reactions
//	POST|DELETE /api/v1/projects/{org}/{project}/discussions/{number}/reactions
//
// Piden project.comment. Poner pasa por la puerta de comentar (bloqueos y límites); quitar la propia, no.

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

const (
	reactChange     = "change"
	reactProposal   = "proposal"
	reactDiscussion = "discussion"
)

func (a *API) registerReactions() {
	b := "/api/v1/projects/{org}/{project}"
	a.handle("POST "+b+"/changes/{tx}/reactions", a.need(a.react(reactChange, true)))
	a.handle("DELETE "+b+"/changes/{tx}/reactions", a.need(a.react(reactChange, false)))
	a.handle("POST "+b+"/proposals/{number}/reactions", a.need(a.react(reactProposal, true)))
	a.handle("DELETE "+b+"/proposals/{number}/reactions", a.need(a.react(reactProposal, false)))
	a.handle("POST "+b+"/discussions/{number}/reactions", a.need(a.react(reactDiscussion, true)))
	a.handle("DELETE "+b+"/discussions/{number}/reactions", a.need(a.react(reactDiscussion, false)))
}

func (a *API) reactionConv() *conv.Service {
	if a.t.Conv != nil {
		return a.t.Conv
	}
	return a.iss.Conv
}

// auditReaction anota quién puso o quitó una reacción; con el token de un agente queda el agente.
func (a *API) auditReaction(r *http.Request, c caller, target uuid.UUID, emoji string, on bool) {
	action := audit.ReactionRemoved
	if on {
		action = audit.ReactionAdded
	}
	ev := audit.Event{Action: action, ResourceKind: "comment", ResourceID: target.String(), IP: c.ip,
		Detail: map[string]any{"proyecto": r.PathValue("project"), "emoji": emoji}}
	if org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org")); err == nil {
		ev.OrgID = &org.ID
	}
	a.au.Log(context.WithoutCancel(r.Context()), ev.By(c.actor))
}

// reactionSubject lee lo que nombra la ruta para quien puede verlo y da su conversación.
func (a *API) reactionSubject(w http.ResponseWriter, r *http.Request, c caller, p store.Project, cp conv.Project, kind string) (conv.Subject, bool) {
	switch kind {
	case reactChange:
		tx, good := txParam(w, r)
		if !good {
			return conv.Subject{}, false
		}
		if !a.landExists(r.Context(), p, tx) {
			fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
			return conv.Subject{}, false
		}
		return a.landSubject(cp, tx), true
	case reactProposal:
		if a.prop.Props == nil {
			fail(w, http.StatusServiceUnavailable, "unavailable", "Las propuestas no están disponibles.")
			return conv.Subject{}, false
		}
		n, err := strconv.Atoi(r.PathValue("number"))
		if err != nil || n < 1 {
			a.failProp(w, proposals.ErrNotFound)
			return conv.Subject{}, false
		}
		pr, err := a.prop.Props.Get(r.Context(), p, n)
		if err != nil {
			a.failProp(w, err)
			return conv.Subject{}, false
		}
		return proposals.Subject(cp, pr.Number), true
	}
	d, _, good := a.discussionOne(w, r, c, p)
	if !good {
		return conv.Subject{}, false
	}
	return conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(d.Number))}, true
}

// react es idempotente: repetir la reacción no la quita y quitar la que no está no falla.
func (a *API) react(kind string, on bool) handler {
	return func(w http.ResponseWriter, r *http.Request, c caller) {
		var in reactionIn
		if on {
			if !readJSON(w, r, &in) {
				return
			}
		} else {
			in.Emoji = r.URL.Query().Get("emoji")
			if v := r.URL.Query().Get("comment_id"); v != "" {
				in.CommentID = &v
			}
		}
		var (
			p    store.Project
			cp   conv.Project
			good bool
		)
		if kind == reactDiscussion {
			_, p, cp, good = a.discussionsIn(w, r, c)
		} else {
			_, p, cp, good = a.projectFor(w, r, c)
		}
		if !good {
			return
		}
		cs := a.reactionConv()
		if cs == nil {
			fail(w, http.StatusServiceUnavailable, "unavailable", "Las reacciones no están disponibles.")
			return
		}
		if !a.can(r.Context(), c, authz.ProjectComment, p) {
			a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
			return
		}
		if on { // poner una reacción es participar; quitar la propia no
			if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
				return
			}
			if a.can(r.Context(), c, authz.ProjectLand, p) {
				r = r.WithContext(conv.WithModerator(r.Context()))
			}
		}
		sub, good := a.reactionSubject(w, r, c, p, cp, kind)
		if !good {
			return
		}
		var cid *uuid.UUID
		if in.CommentID != nil && *in.CommentID != "" {
			id, err := uuid.Parse(*in.CommentID)
			if err != nil {
				failDetails(w, http.StatusUnprocessableEntity, "invalid", "comment_id no es un identificador de comentario.", badCommentID)
				return
			}
			cid = &id
		}
		ctx := r.Context()
		target, err := cs.ReactionTarget(ctx, sub, cid)
		if err != nil {
			a.failReaction(w, err)
			return
		}
		changed, err := cs.SetReaction(ctx, target, c.actor.ID, in.Emoji, on)
		if err != nil {
			a.failReaction(w, err)
			return
		}
		if changed {
			a.auditReaction(r, c, target, in.Emoji, on)
		}
		counts, err := cs.ReactionCounts(ctx, target)
		if err != nil {
			a.failReaction(w, err)
			return
		}
		out := reactionOut{Emoji: in.Emoji, Reacted: on, Changed: changed, Reactions: []reactionCountJSON{}}
		if cid != nil {
			out.CommentID = cid.String()
		}
		for _, rc := range counts {
			out.Reactions = append(out.Reactions, reactionCountJSON{Emoji: rc.Emoji, Count: rc.Count})
		}
		ok(w, out)
	}
}

func (a *API) failReaction(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, conv.ErrBadEmoji):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
	case errors.Is(err, conv.ErrNotFound): // borrado, oculto o de otra conversación: como si no estuviera
		fail(w, http.StatusNotFound, "not_found", "No existe ese comentario.")
	default:
		a.failConv(w, err)
	}
}

func init() {
	add := func(path, tag, what string) {
		docs["POST "+projectGroup+path] = opDoc{Tag: tag, Summary: "Reaccionar " + what, Perm: authz.ProjectComment, Body: reactionIn{}, Resp: reactionOut{},
			Desc: "Sin `comment_id`, a la descripción; con él, a un comentario de esa conversación. `emoji`: `+1`, `-1`, `risa`, `celebrar`, `confuso`, `corazon`, `cohete` u `ojos`. Es idempotente (`changed` dice si algo cambió). Pasa por la misma puerta que comentar."}
		docs["DELETE "+projectGroup+path] = opDoc{Tag: tag, Summary: "Quitar una reacción " + what, Perm: authz.ProjectComment, Resp: reactionOut{},
			Query: []Param{{Name: "emoji", In: "query", Type: "string", Required: true, Desc: "La reacción que se quita."},
				{Name: "comment_id", In: "query", Type: "string", Desc: "El comentario; sin él, la descripción."}},
			Desc: "Quita solo la reacción de quien llama. Quitar una que no estaba no falla: `changed` es `false`."}
	}
	add("/changes/{tx}/reactions", tConv, "a un cambio")
	add("/proposals/{number}/reactions", tProps, "a una propuesta")
	add("/discussions/{number}/reactions", tDiscs, "a una discusión")
}
