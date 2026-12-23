package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/proposals"
)

// Un comentario suelto de un issue, una propuesta, un cambio o una discusión. Lee quien lee la conversación. Su ETag es el que
// pide If-Match para editarlo o borrarlo sin pisar a otro (condicional.go): por eso no lleva reacciones, que lo cambiarían sin
// que el texto cambie.

func (a *API) issueCommentGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, cp, good := a.projectFor(w, r, c)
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
	a.oneComment(w, r, a.iss.Conv, issues.Subject(cp, n))
}

func (a *API) propCommentGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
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
	a.oneComment(w, r, a.t.Conv, proposals.Subject(cp, pr.Number))
}

func (a *API) changeCommentGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	if !a.landExists(r.Context(), p, tx) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return
	}
	a.oneComment(w, r, a.t.Conv, a.landSubject(cp, tx))
}

func (a *API) discussionCommentGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.discussionsIn(w, r, c)
	if !good {
		return
	}
	d, _, good := a.discussionOne(w, r, c, p)
	if !good {
		return
	}
	a.oneComment(w, r, a.iss.Conv, conv.Subject{Project: cp, Kind: "discussion", Key: strconv.Itoa(int(d.Number))})
}

// oneComment contesta con el comentario {id} de sub.
func (a *API) oneComment(w http.ResponseWriter, r *http.Request, cs *conv.Service, sub conv.Subject) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", noSuchComment)
		return
	}
	x, err := cs.OneComment(r.Context(), sub, id)
	if errors.Is(err, conv.ErrNotFound) {
		fail(w, http.StatusNotFound, "not_found", noSuchComment)
		return
	}
	if err != nil {
		a.failConv(w, err)
		return
	}
	cm := x.Comment
	ok(w, commentJSON{ID: cm.ID.String(), Author: assigneeJSON{Handle: cm.Author.Name, Kind: kindOf(cm.Author.Kind)}, Body: cm.Raw,
		HiddenText: hiddenMarkdown(cm.Raw, cm.HTML), CreatedAt: cm.CreatedAt, Reply: x.Reply})
}
