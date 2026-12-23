package api

import (
	"cmp"
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

// La conversación de una propuesta: los mismos hilos que se ven en la web. Las líneas comentadas apuntan a la versión
// vigente (`anchor.tx` es el número de versión).

func (a *API) propComments(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	_, _, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	a.threadPage(w, r, a.t.Conv, proposals.Subject(cp, pr.Number))
}

func (a *API) propComment(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActComment); !good {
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
	var in commentIn
	if !readJSON(w, r, &in) {
		return
	}
	ci := conv.CommentInput{Body: in.Body}
	switch {
	case in.Thread != "":
		id, err := uuid.Parse(in.Thread)
		if err != nil {
			a.failConv(w, conv.ErrBadThread)
			return
		}
		ci.ThreadID = &id
	case in.Cell != 0:
		if in.Line != 0 || in.Start != 0 {
			a.failConv(w, conv.ErrBadCell)
			return
		}
		an, err := a.prop.Props.CellAnchor(r.Context(), p, pr, in.Path, in.Side, in.Cell)
		if err != nil {
			a.failConv(w, err)
			return
		}
		ci.Anchor = an
	case in.wholeFile():
		an, good := a.propFileAnchor(w, r, p, pr, in.Path)
		if !good {
			return
		}
		ci.Anchor = an
	case in.Path != "":
		diff, there, err := a.prop.Props.FileDiff(r.Context(), p, pr, in.Path)
		if err != nil {
			a.failProp(w, err)
			return
		}
		var lines []conv.CtxLine
		bad := conv.ErrBadAnchor
		in.Side = cmp.Or(in.Side, "new")
		if there {
			lines, bad = conv.RangeFromDiff(diff, in.Side, in.Start, in.Line, 3)
		} else {
			diff = ""
		}
		if bad != nil {
			a.failAnchor(w, bad, diff, in.Path, in.Side)
			return
		}
		ci.Anchor = &conv.Anchor{Tx: uint64(pr.Rev), Path: in.Path, Side: in.Side, Start: in.Start, Line: in.Line, Ctx: lines}
	}
	cm, err := a.t.Conv.AddComment(a.triageCtx(r, c, p), proposals.Subject(cp, pr.Number), c.convActor(), ci)
	if err != nil {
		a.failConv(w, err)
		return
	}
	// Como en la web: a la autora o a quienes aprueban, y a quienes la siguen.
	if by, err := a.d.Q.GetUser(r.Context(), c.actor.ID); err == nil {
		a.prop.Props.NotifyComment(r.Context(), p, pr, by, cm)
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(commentJSON{ID: cm.ID.String(), Author: assigneeJSON{Handle: cm.AuthorName, Kind: kindOf(cm.AuthorKind)}, Body: cm.Body, CreatedAt: cm.CreatedAt.Time,
		URL: a.base(org, p) + "/propuestas/" + strconv.Itoa(pr.Number) + "#c-" + cm.ID.String()})
}

// propFileAnchor ancla un comentario a un archivo entero de la versión actual de pr. No le pide nada a jig: basta con que
// esté en la versión.
func (a *API) propFileAnchor(w http.ResponseWriter, r *http.Request, p store.Project, pr proposals.Proposal, path string) (*conv.Anchor, bool) {
	_, there, err := a.prop.Props.File(r.Context(), p, pr, path, false)
	if err != nil {
		a.failProp(w, err)
		return nil, false
	}
	if !there {
		a.failConv(w, conv.ErrNotInChange)
		return nil, false
	}
	return conv.FileAnchor(uint64(pr.Rev), path), true
}
