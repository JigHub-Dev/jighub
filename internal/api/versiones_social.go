package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/releases"
	"jighub/internal/store"
)

// La discusión de anuncio y las reacciones de una versión por la API, con las reglas de la web (internal/web/versiones_discusion.go).
//
//	POST   /api/v1/projects/{org}/{project}/releases/{tag}/discussion   abre su discusión (quien mantiene; una por versión)
//	POST   /api/v1/projects/{org}/{project}/releases/{tag}/reactions    pone una reacción
//	DELETE /api/v1/projects/{org}/{project}/releases/{tag}/reactions    quita la propia
//
// Las reacciones piden lo mismo que las de un issue (issues_interaccion.go). La ficha de la versión trae las cuentas y, a quien
// puede verla, su discusión. Un borrador no tiene ninguna de las dos.

func (a *API) registerReleaseSocial(base string) {
	a.handle("POST "+base+"/releases/{tag}/discussion", a.need(a.relDiscuss))
	a.handle("POST "+base+"/releases/{tag}/reactions", a.need(a.relReact))
	a.handle("DELETE "+base+"/releases/{tag}/reactions", a.need(a.relUnreact))
}

type releaseDiscussionJSON struct {
	Number int    `json:"number"`
	URL    string `json:"url"`
}

type releaseReactionIn struct {
	Emoji string `json:"emoji"` // +1, -1, risa, celebrar, confuso, corazon, cohete u ojos
}

func releaseSubject(cp conv.Project, tag string) conv.Subject {
	return conv.Subject{Project: cp, Kind: conv.ReleaseKind, Key: tag}
}

// relSocial pone en la ficha de una versión publicada sus reacciones y la discusión que quien llama puede ver. Un fallo al
// leerlas deja la ficha sin ellas, como en la web.
func (a *API) relSocial(ctx context.Context, c caller, p store.Project, cp conv.Project, base string, rel releases.Release, j *releaseJSON) {
	if rel.Draft {
		return
	}
	if a.iss.Conv != nil {
		cv, err := a.iss.Conv.Load(ctx, releaseSubject(cp, rel.Tag), conv.Viewer{})
		switch {
		case err != nil:
			slog.ErrorContext(ctx, "api: reacciones de una versión", "error", err)
		case cv.Description.Hidden == nil:
			for _, rc := range cv.Description.Reactions {
				j.Reactions = append(j.Reactions, reactionCountJSON{Emoji: rc.Emoji.Key, Count: rc.Count})
			}
		}
	}
	if a.com.Com == nil || !p.DiscussionsOn {
		return
	}
	d, err := a.com.Com.ReleaseDiscussion(ctx, p.ID, rel.ID)
	switch {
	case err != nil:
		slog.ErrorContext(ctx, "api: discusión de una versión", "error", err)
	case d != nil && (!d.Hidden || a.discussionModerator(ctx, c, p)):
		j.Discussion = &releaseDiscussionJSON{Number: int(d.Number), URL: base + "/discusiones/" + strconv.Itoa(int(d.Number))}
	}
}

// relDiscuss abre la discusión de anuncio. La abre una persona que mantiene el proyecto, o un agente si él y quien responde
// por él pueden publicar versiones (project.land).
func (a *API) relDiscuss(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.discussionsIn(w, r, c)
	if !good {
		return
	}
	agent := c.actor.Kind == "agent"
	perm := authz.ProjectSettings
	if agent {
		perm = authz.ProjectLand
	}
	if !a.can(r.Context(), c, perm, p) {
		a.deny(w, r, c, perm, "project", p.ID.String())
		return
	}
	may := false
	if agent {
		may = a.d.Authz.CanBacked(r.Context(), c.actor, authz.ProjectLand, authz.ProjectRes(p))
	} else {
		may = a.discussionModerator(r.Context(), c, p)
	}
	if !may {
		fail(w, http.StatusForbidden, "forbidden", "La discusión de una versión la abre quien mantiene el proyecto, o un agente si él y quien responde por él pueden publicar versiones.")
		return
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActDiscussion); !good {
		return
	}
	rel, good := a.relOf(w, r, c, p)
	if !good {
		return
	}
	if rel.Draft {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Un borrador no tiene discusión: publica la versión primero.")
		return
	}
	ctx := r.Context()
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	d, err := a.com.Com.OpenReleaseDiscussion(ctx, community.NewDiscussion{Project: p, Author: u, Title: community.ReleaseDiscussionTitle(rel.Title, rel.Tag),
		IsMaintainer: true, BodyBytes: len(community.ReleaseDiscussionText), Release: rel.ID})
	if errors.Is(err, community.ErrReleaseDiscussed) {
		failConflict(w, "conflict", err)
		return
	}
	if err != nil {
		a.failOpenDiscussion(w, r, c, p, err)
		return
	}
	sub := conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(d.Number))}
	// Quien la abre la sigue.
	if err := a.iss.Conv.AutoSubscribe(ctx, sub, u.ID, conv.ReasonAuthor); err != nil {
		slog.WarnContext(ctx, "api: quien abrió la discusión no quedó siguiéndola", "número", d.Number, "error", err)
	}
	// La discusión ya está abierta y enlazada: sin texto sigue siendo la de la versión, como en la web.
	if err := a.iss.Conv.SetDescription(conv.Charged(ctx), sub, c.convActor(), community.ReleaseDiscussionText); err != nil {
		slog.ErrorContext(ctx, "api: la discusión de la versión se abrió sin texto", "número", d.Number, "error", err)
	}
	a.iss.Conv.Announce(ctx, sub, c.convActor(), conv.OccurredDiscussionOpened)
	a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: "discussion.release.open", ResourceKind: "discussion", ResourceID: p.ID.String() + ":" + sub.Key,
		IP: c.ip, Detail: map[string]any{"version": rel.Tag}}.By(c.actor))
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(releaseDiscussionJSON{Number: int(d.Number), URL: a.discussionURL(org, p, d.Number)})
}

func (a *API) relReact(w http.ResponseWriter, r *http.Request, c caller) {
	var in releaseReactionIn
	if !readJSON(w, r, &in) {
		return
	}
	a.relReaction(w, r, c, in.Emoji, true)
}

// relUnreact: DELETE /releases/{tag}/reactions?emoji=…
func (a *API) relUnreact(w http.ResponseWriter, r *http.Request, c caller) {
	a.relReaction(w, r, c, r.URL.Query().Get("emoji"), false)
}

// relReaction es idempotente: repetir la reacción no la quita y quitar la que no está no falla.
func (a *API) relReaction(w http.ResponseWriter, r *http.Request, c caller, emoji string, on bool) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if a.iss.Conv == nil {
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
	rel, good := a.relOf(w, r, c, p)
	if !good {
		return
	}
	if rel.Draft {
		fail(w, http.StatusNotFound, "not_found", "Un borrador no tiene reacciones.")
		return
	}
	ctx := r.Context()
	target, err := a.iss.Conv.EnsureDescriptionID(ctx, releaseSubject(cp, rel.Tag))
	if err != nil {
		a.failReleaseReaction(w, err)
		return
	}
	changed, err := a.iss.Conv.SetReaction(ctx, target, c.actor.ID, emoji, on)
	if err != nil {
		a.failReleaseReaction(w, err)
		return
	}
	if changed {
		a.auditReaction(r, c, target, emoji, on)
	}
	counts, err := a.iss.Conv.ReactionCounts(ctx, target)
	if err != nil {
		a.failReleaseReaction(w, err)
		return
	}
	out := reactionOut{Emoji: emoji, Reacted: on, Changed: changed, Reactions: []reactionCountJSON{}}
	for _, rc := range counts {
		out.Reactions = append(out.Reactions, reactionCountJSON{Emoji: rc.Emoji, Count: rc.Count})
	}
	ok(w, out)
}

func (a *API) failReleaseReaction(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, conv.ErrBadEmoji):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
	case errors.Is(err, conv.ErrNotFound): // oculta por moderación: como si no estuviera
		fail(w, http.StatusNotFound, "not_found", "No existe esa versión.")
	default:
		a.failConv(w, err)
	}
}

func init() {
	for k, v := range map[string]opDoc{
		"POST " + projectGroup + "/releases/{tag}/discussion": {Tag: tVers, Summary: "Abrir la discusión de una versión", Perm: authz.ProjectSettings, Resp: releaseDiscussionJSON{}, Status: 201,
			Desc: "Abre la discusión de anuncio de una versión publicada: una persona que mantiene el proyecto, o un agente si él y quien responde por él pueden publicar versiones (`project.land`). Con las discusiones encendidas (si no, 404) y en una categoría de anuncios sin archivar. Una por versión: si ya la tiene, 409 `conflict`. Un borrador responde 422."},
		"POST " + projectGroup + "/releases/{tag}/reactions": {Tag: tVers, Summary: "Reaccionar a una versión", Perm: authz.ProjectComment, Body: releaseReactionIn{}, Resp: reactionOut{},
			Desc: "`emoji`: `+1`, `-1`, `risa`, `celebrar`, `confuso`, `corazon`, `cohete` u `ojos`. Es idempotente: repetir la reacción no la quita (`changed` dice si algo cambió). Pasa por la misma puerta que comentar. Un borrador responde 404. Responde con las cuentas de la versión."},
		"DELETE " + projectGroup + "/releases/{tag}/reactions": {Tag: tVers, Summary: "Quitar una reacción de una versión", Perm: authz.ProjectComment, Resp: reactionOut{},
			Query: []Param{{Name: "emoji", In: "query", Type: "string", Required: true, Desc: "La reacción que se quita."}},
			Desc:  "Quita solo la reacción de quien llama. Quitar una que no estaba no falla: `changed` es `false`."},
	} {
		docs[k] = v
	}
}
