package api

import (
	"encoding/json"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/proposals"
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
	if r, good = a.talk(w, r, a.t.Conv, proposals.Subject(cp, pr.Number)); !good {
		return
	}
	cv, err := a.t.Conv.Load(r.Context(), proposals.Subject(cp, pr.Number), conv.Viewer{})
	if err != nil {
		a.failConv(w, err)
		return
	}
	threads := []threadJSON{}
	seen := map[string]bool{}
	for _, e := range cv.Entries {
		if e.Thread != nil && !e.Thread.Root.Deleted {
			t := threadOf(*e.Thread)
			seen[t.ID] = true
			threads = append(threads, t)
		}
	}
	for _, l := range cv.Lines {
		if !l.Root.Deleted && !seen[l.Root.ID.String()] {
			threads = append(threads, threadOf(l))
		}
	}
	if pg, good := paginate(w, r, threads, func(t threadJSON) string { return t.ID }, seqKey); good {
		ok(w, pg)
	}
}

func (a *API) propComment(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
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
	case in.Path != "":
		diff, there, err := a.prop.Props.FileDiff(r.Context(), p, pr, in.Path)
		if err != nil {
			a.failProp(w, err)
			return
		}
		var lines []conv.CtxLine
		found := false
		if there {
			lines, found = conv.ContextFromDiff(diff, in.Side, in.Line, 3)
		}
		if !found {
			a.failConv(w, conv.ErrBadAnchor)
			return
		}
		ci.Anchor = &conv.Anchor{Tx: uint64(pr.Rev), Path: in.Path, Side: in.Side, Line: in.Line, Ctx: lines}
	}
	cm, err := a.t.Conv.AddComment(a.triageCtx(r, c, p), proposals.Subject(cp, pr.Number), c.convActor(), ci)
	if err != nil {
		a.failConv(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(commentJSON{ID: cm.ID.String(), Author: assigneeJSON{Handle: cm.AuthorName, Kind: kindOf(cm.AuthorKind)}, Body: cm.Body, CreatedAt: cm.CreatedAt.Time})
}
