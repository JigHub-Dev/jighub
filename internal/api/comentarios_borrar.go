package api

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
	"jighub/internal/issues"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// Borrar un comentario propio de un issue, una propuesta, un cambio o una discusión (lo que en la web hace «Borrar»). Es el borrado
// con historial de conv: queda marcado y su texto en el historial. Borrar lo que escribió otra persona es moderar, y eliminar para
// siempre lo borrado sigue siendo de la web. La descripción no es un comentario y no se borra.

func (a *API) issueCommentDelete(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, cp, good := a.editable(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	if _, err := a.iss.Issues.Get(r.Context(), cp, n); err != nil {
		a.failIssue(w, err)
		return
	}
	a.deleteOwnComment(w, r, c, a.iss.Conv, p, issues.Subject(cp, n), a.failIssue)
}

func (a *API) propCommentDelete(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, cp, good := a.editable(w, r, c)
	if !good {
		return
	}
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || n < 1 {
		a.failProp(w, proposals.ErrNotFound)
		return
	}
	pr, err := a.prop.Props.Get(r.Context(), p, n)
	if err != nil {
		a.failProp(w, err)
		return
	}
	a.deleteOwnComment(w, r, c, a.t.Conv, p, proposals.Subject(cp, pr.Number), a.failConv)
}

func (a *API) changeCommentDelete(w http.ResponseWriter, r *http.Request, c caller) {
	r, p, cp, good := a.editable(w, r, c)
	if !good {
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	a.deleteOwnComment(w, r, c, a.t.Conv, p, a.landSubject(cp, tx), a.failConv)
}

func (a *API) discussionCommentDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.discussionsIn(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	d, _, good := a.discussionOne(w, r, c, p)
	if !good {
		return
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
		return
	}
	sub := conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(d.Number))}
	a.deleteOwnComment(w, r, c, a.iss.Conv, p, sub, a.failConv)
}

// deleteOwnComment comprueba que {id} es un comentario publicado de ese asunto y de quien llama, lo borra y lo anota en la
// auditoría. Un borrador de revisión no entra: borrarlo no deja historial.
func (a *API) deleteOwnComment(w http.ResponseWriter, r *http.Request, c caller, cs *conv.Service, p store.Project, sub conv.Subject, failed func(http.ResponseWriter, error)) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", noSuchComment)
		return
	}
	cm, err := cs.Comment(r.Context(), id)
	if err != nil && !errors.Is(err, conv.ErrNotFound) {
		failed(w, err)
		return
	}
	if err != nil || cm.ProjectID != p.ID || cm.SubjectKind != sub.Kind || cm.SubjectKey != sub.Key || cm.Role != "comment" || cm.DeletedAt.Valid || cm.PendingBy != nil {
		fail(w, http.StatusNotFound, "not_found", noSuchComment)
		return
	}
	if cm.AuthorID == nil || *cm.AuthorID != c.actor.ID {
		fail(w, http.StatusForbidden, "forbidden", "Solo puedes borrar lo que escribiste tú.")
		return
	}
	if err := cs.DeleteComment(r.Context(), id, c.convActor()); err != nil {
		failed(w, err)
		return
	}
	a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &p.OrgID, Action: audit.CommentDelete, ResourceKind: "comment", ResourceID: id.String(),
		Detail: map[string]any{"proyecto": p.ID.String(), "sujeto": sub.Kind + ":" + sub.Key, "origen": "api"}, IP: c.ip}.By(c.actor))
	w.WriteHeader(http.StatusNoContent)
}
