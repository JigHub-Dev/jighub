package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"

	"jighub/internal/audit"
	"jighub/internal/community"
	"jighub/internal/issues"
)

type issueConversionUndone struct {
	Discussion int  `json:"discussion"` // la discusión, que sigue como estaba
	Reopened   bool `json:"reopened"`
}

// undoIssueToDiscussion deshace «Convertir en discusión», con los mismos permisos que convertir.
func (a *API) undoIssueToDiscussion(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, cp, good := a.converter(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	i, err := a.iss.Issues.Get(r.Context(), cp, n)
	if err != nil {
		a.failIssue(w, err)
		return
	}
	if r, good = a.gateWrite(w, r, c, p, community.ActDiscussion); !good {
		return
	}
	ctx := r.Context()
	d, reopened, err := a.iss.Issues.UndoDiscussion(ctx, cp, i.Number, c.convActor())
	switch {
	case errors.Is(err, issues.ErrNotConverted), errors.Is(err, issues.ErrTransferred):
		failConflict(w, "conflict", err)
		return
	case err != nil:
		a.failIssue(w, err)
		return
	}
	a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: "moderation.issue.undo_discussion", ResourceKind: "issue",
		ResourceID: org.Slug + "/" + p.Slug + "#" + strconv.Itoa(i.Number), IP: c.ip, Detail: map[string]any{"discusion": d}}.By(c.actor))
	_ = json.NewEncoder(w).Encode(issueConversionUndone{Discussion: int(d), Reopened: reopened})
}
