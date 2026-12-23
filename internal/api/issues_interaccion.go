package api

import (
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/issues"
)

// Interacción de un issue por la API: reacciones y suscripción. Los permisos son los de la web, por Can(): reaccionar pide
// project.comment; suscribirse o silenciar, project.read (es algo de quien mira, no cambia el issue). Fijar va en el PATCH del
// issue (`pinned`), con project.land.

type reactionIn struct {
	Emoji     string  `json:"emoji"`                // +1, -1, risa, celebrar, confuso, corazon, cohete u ojos
	CommentID *string `json:"comment_id,omitempty"` // un comentario del issue; sin él, la descripción
}

type reactionCountJSON struct {
	Emoji string `json:"emoji"`
	Count int    `json:"count"`
}

type reactionOut struct {
	Emoji     string              `json:"emoji"`
	CommentID string              `json:"comment_id,omitempty"` // vacío = la descripción
	Reacted   bool                `json:"reacted"`              // si quien llama tiene ahora esa reacción
	Changed   bool                `json:"changed"`              // false si ya estaba así
	Reactions []reactionCountJSON `json:"reactions"`            // cuentas del comentario o la descripción
}

type subscriptionIn struct {
	State string `json:"state,omitempty"` // subscribed (por defecto) | all (además, cada comentario) | muted
}

type subscriptionOut struct {
	State string `json:"state"` // subscribed | all | muted
}

// reactionTarget comprueba permisos y devuelve el comentario (o la descripción) al que cuelga la reacción, y la petición con la
// marca de quien puede reaccionar aunque esté bloqueado (quien modera o hace triaje).
func (a *API) reactionTarget(w http.ResponseWriter, r *http.Request, c caller, commentID string, gate bool) (*http.Request, uuid.UUID, bool) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return r, uuid.Nil, false
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return r, uuid.Nil, false
	}
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return r, uuid.Nil, false
	}
	if gate { // poner una reacción es participar; quitar la propia no
		nr, good := a.gateWrite(w, r, c, p, community.ActComment)
		if !good {
			return r, uuid.Nil, false
		}
		r = nr
		if a.can(r.Context(), c, authz.ProjectLand, p) {
			r = r.WithContext(conv.WithModerator(r.Context()))
		}
	}
	if _, err := a.iss.Issues.Get(r.Context(), cp, n); err != nil {
		a.failIssue(w, err)
		return r, uuid.Nil, false
	}
	var cid *uuid.UUID
	if commentID != "" {
		id, err := uuid.Parse(commentID)
		if err != nil {
			failDetails(w, http.StatusUnprocessableEntity, "invalid", "comment_id no es un identificador de comentario.", badCommentID)
			return r, uuid.Nil, false
		}
		cid = &id
	}
	t, err := a.iss.Conv.ReactionTarget(r.Context(), issues.Subject(cp, n), cid)
	if err != nil {
		a.failIssue(w, err)
		return r, uuid.Nil, false
	}
	return r, t, true
}

func (a *API) reactionDone(w http.ResponseWriter, r *http.Request, c caller, in reactionIn, target uuid.UUID, on, changed bool) {
	if changed {
		a.auditReaction(r, c, target, in.Emoji, on)
	}
	counts, err := a.iss.Conv.ReactionCounts(r.Context(), target)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	out := reactionOut{Emoji: in.Emoji, Reacted: on, Changed: changed, Reactions: []reactionCountJSON{}}
	if in.CommentID != nil && *in.CommentID != "" {
		out.CommentID = *in.CommentID
	}
	for _, rc := range counts {
		out.Reactions = append(out.Reactions, reactionCountJSON{Emoji: rc.Emoji, Count: rc.Count})
	}
	ok(w, out)
}

// issueReact: POST /issues/{number}/reactions. Idempotente: repetir la misma reacción no la quita.
func (a *API) issueReact(w http.ResponseWriter, r *http.Request, c caller) {
	var in reactionIn
	if !readJSON(w, r, &in) {
		return
	}
	cid := ""
	if in.CommentID != nil {
		cid = *in.CommentID
	}
	r, target, good := a.reactionTarget(w, r, c, cid, true)
	if !good {
		return
	}
	changed, err := a.iss.Conv.SetReaction(r.Context(), target, c.actor.ID, in.Emoji, true)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	a.reactionDone(w, r, c, in, target, true, changed)
}

// issueUnreact: DELETE /issues/{number}/reactions?emoji=…&comment_id=…
func (a *API) issueUnreact(w http.ResponseWriter, r *http.Request, c caller) {
	in := reactionIn{Emoji: r.URL.Query().Get("emoji")}
	if v := r.URL.Query().Get("comment_id"); v != "" {
		in.CommentID = &v
	}
	cid := ""
	if in.CommentID != nil {
		cid = *in.CommentID
	}
	r, target, good := a.reactionTarget(w, r, c, cid, false)
	if !good {
		return
	}
	changed, err := a.iss.Conv.SetReaction(r.Context(), target, c.actor.ID, in.Emoji, false)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	a.reactionDone(w, r, c, in, target, false, changed)
}

// issueSubscribe: PUT /issues/{number}/subscription con {"state":"subscribed"|"all"|"muted"}. Sin cuerpo, suscribe.
func (a *API) issueSubscribe(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	var in subscriptionIn
	// Un cuerpo vacío es «suscribirme»; si trae algo, debe ser JSON válido.
	if !readBody(w, r, &in, bodyRules{max: 4 << 10, optional: true}) {
		return
	}
	if in.State == "" {
		in.State = conv.SubSubscribed
	}
	var err error
	switch in.State {
	case conv.SubSubscribed:
		err = a.iss.Issues.Subscribe(r.Context(), cp, n, c.actor.ID)
	case issues.SubAll:
		err = a.iss.Issues.SubscribeAll(r.Context(), cp, n, c.actor.ID)
	case conv.SubMuted:
		err = a.iss.Issues.Mute(r.Context(), cp, n, c.actor.ID)
	default:
		err = campoerr.Con(conv.ErrBadSubscription, campoerr.Dato{Field: "state", Allowed: []string{conv.SubSubscribed, issues.SubAll, conv.SubMuted}})
	}
	if err != nil {
		a.failIssue(w, err)
		return
	}
	ok(w, subscriptionOut{State: in.State})
}

// issueUnsubscribe: DELETE /issues/{number}/subscription. Quita la suscripción o el silencio; es idempotente.
func (a *API) issueUnsubscribe(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	if _, err := a.iss.Issues.Unsubscribe(r.Context(), cp, n, c.actor.ID); err != nil {
		a.failIssue(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
