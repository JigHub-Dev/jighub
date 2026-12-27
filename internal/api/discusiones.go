package api

import (
	"errors"
	"net/http"
	"strconv"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

// Votos a favor de una discusión por la API (docs/COMUNIDAD-WEB.md, «Discusiones avanzadas»). Las rutas las registra SetCommunity (comunidad.go),
// porque solo existen con la capa de comunidad conectada.
//
//	POST   /api/v1/projects/{org}/{project}/discussions/{number}/vote   pone el voto de quien llama
//	DELETE /api/v1/projects/{org}/{project}/discussions/{number}/vote   lo quita
//
// Solo votan personas: un agente recibe 403 (vota la persona que lo dirige), igual que en la web. El permiso es `project.comment`, el mismo
// que pide comentar: un token de solo lectura no vota. Poner el voto pasa por la puerta de moderación (bloqueo del proyecto, interruptor
// y límites, como comentar); quitar el propio no, igual que en la web. Los dos son idempotentes. Votar no avisa a nadie (docs/DECISIONES.md).

const voteBase = "/api/v1/projects/{org}/{project}/discussions/{number}/vote"

func (a *API) registerDiscussions() {
	a.handle("POST "+discussionImportPath, a.need(a.discussionImport)) // discusiones_importar.go
	a.registerDiscussionReading()                                      // discusiones_lectura.go
	a.registerDiscussionEditing()                                      // discusiones_editar.go
	a.registerPolls()                                                  // encuestas.go
	a.registerDiscussionTransfer()                                     // discusiones_trasladar.go
	a.registerSavedLater()                                             // para_despues.go
	a.handle("POST "+voteBase, a.need(a.discussionVote))
	a.handle("DELETE "+voteBase, a.need(a.discussionUnvote))
	a.handle("PUT "+discussionSubscriptionPath, a.need(a.discussionSubscribe)) // discusiones_seguir.go
	a.handle("DELETE "+discussionSubscriptionPath, a.need(a.discussionUnsubscribe))
	a.handle("PUT "+categoryFollowPath, a.need(a.categoryFollow)) // discusiones_temas.go
	a.handle("DELETE "+categoryFollowPath, a.need(a.categoryUnfollow))
	a.handle("GET "+discussionFollowsPath, a.need(a.discussionFollows))
	a.handle("PUT "+labelFollowPath, a.need(a.labelFollow))
	a.handle("DELETE "+labelFollowPath, a.need(a.labelUnfollow))
	a.handle("PATCH "+discussionsBase+"/{number}/labels", a.need(a.discussionLabelsPatch)) // etiquetas_juntas.go
	a.handle("PUT "+discussionLabelPath, a.need(a.discussionLabelPut))                     // discusiones_etiquetas.go
	a.handle("DELETE "+discussionLabelPath, a.need(a.discussionLabelDelete))
}

// voteOut es el estado del voto de quien llama sobre la discusión, con el total.
type voteOut struct {
	Number  int  `json:"number"`  // número de la discusión
	Voted   bool `json:"voted"`   // si quien llama tiene ahora el voto
	Changed bool `json:"changed"` // false si ya estaba así
	Votes   int  `json:"votes"`   // votos a favor de la discusión
}

func (a *API) discussionVote(w http.ResponseWriter, r *http.Request, c caller) {
	a.voteDiscussion(w, r, c, true)
}
func (a *API) discussionUnvote(w http.ResponseWriter, r *http.Request, c caller) {
	a.voteDiscussion(w, r, c, false)
}

func (a *API) voteDiscussion(w http.ResponseWriter, r *http.Request, c caller, on bool) {
	ctx := r.Context()
	if a.com.Com == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La capa de comunidad no está disponible.")
		return
	}
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || n < 1 {
		fail(w, http.StatusNotFound, "not_found", "No existe esa discusión.")
		return
	}
	if c.actor.Kind == "agent" {
		fail(w, http.StatusForbidden, "forbidden", community.ErrAgentVote.Error()+".")
		return
	}
	if !a.can(ctx, c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	d, found := a.discussionFor(w, r, p, u, n)
	if !found {
		return
	}
	if on { // poner el voto es participar; quitar el propio no
		if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
			return
		}
		ctx = r.Context()
	}
	before, err := a.com.Com.VotesOf(ctx, d, &u.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el voto.")
		return
	}
	if err := a.com.Com.VoteDiscussion(ctx, u, d, on); err != nil {
		a.failVote(w, err)
		return
	}
	after, err := a.com.Com.VotesOf(ctx, d, &u.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el voto.")
		return
	}
	out := voteOut{Number: n, Voted: after.Mine[d.ID], Votes: after.Counts[d.ID]}
	out.Changed = before.Mine[d.ID] != out.Voted
	ok(w, out)
}

// discussionFor lee la discusión de la ruta. Sin discusiones activadas, o si está oculta y quien llama no modera el proyecto, es un 404 igual
// que si no existiera (como en la web).
func (a *API) discussionFor(w http.ResponseWriter, r *http.Request, p store.Project, u store.User, n int) (store.Discussion, bool) {
	ctx := r.Context()
	notFound := func() (store.Discussion, bool) {
		fail(w, http.StatusNotFound, "not_found", "No existe esa discusión.")
		return store.Discussion{}, false
	}
	if !p.DiscussionsOn {
		return notFound()
	}
	d, _, err := a.com.Com.DiscussionByNumber(ctx, p.ID, int32(n))
	if err != nil {
		if errors.Is(err, community.ErrNotFound) {
			return notFound()
		}
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la discusión.")
		return store.Discussion{}, false
	}
	if d.Hidden {
		maintainer := false
		if a.com.Access != nil {
			_, maintainer = a.com.Access(ctx, u, p)
		}
		if !maintainer {
			return notFound()
		}
	}
	return d, true
}

// failVote traduce los errores de la capa de comunidad al código de la API.
func (a *API) failVote(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, community.ErrAgentVote):
		fail(w, http.StatusForbidden, "forbidden", err.Error()+".")
	case errors.Is(err, community.ErrVoteLocked):
		fail(w, http.StatusForbidden, "locked", err.Error()+".")
	case errors.Is(err, community.ErrBlocked):
		fail(w, http.StatusForbidden, community.CodeBlockedInProject, blockedMessage)
	case community.IsUser(err):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error()+".", err)
	default:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo guardar el voto.")
	}
}
