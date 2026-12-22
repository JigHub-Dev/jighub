package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/revert"
)

type revertIn struct {
	Motive string `json:"motive,omitempty"`
	DryRun bool   `json:"dry_run,omitempty"`
}

type revertOut struct {
	Reverts uint64 `json:"reverts"`
	// Tx es el cambio nuevo; no va en un ensayo ni si una zona protegida lo retuvo.
	Tx              uint64 `json:"tx,omitempty"`
	URL             string `json:"url,omitempty"`
	PendingApproval bool   `json:"pending_approval"`
	Approval        string `json:"approval,omitempty"`
	DryRun          bool   `json:"dry_run"`
	// Clean dice que la reversión entra sin chocar; si no, Conflicts dice dónde.
	Clean     bool        `json:"clean"`
	Conflicts []propClash `json:"conflicts,omitempty"`
	// Zones son las zonas protegidas que retendrían el cambio (solo en un ensayo).
	Zones []string `json:"zones,omitempty"`
}

// changeRevert deshace un @N con el `revert` de jig (internal/revert), igual que la página «Revertir» de la web. La cabecera
// `Idempotency-Key` identifica el envío: repetida, jig contesta lo de la primera vez.
func (a *API) changeRevert(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, good := txParam(w, r)
	if !good || !a.needLand(w, r, c, p, "change", strconv.FormatUint(tx, 10)) || !a.gateBlocked(w, r, c, p) {
		return
	}
	var in revertIn
	if !decodeBody(w, r, &in) {
		return
	}
	reason := strings.TrimSpace(in.Motive)
	if !in.DryRun {
		if msg := revert.CheckReason(reason); msg != "" {
			fail(w, http.StatusUnprocessableEntity, "invalid", msg)
			return
		}
	}
	if !in.DryRun && !a.canEnter(w, r, c, p) {
		return
	}
	ctx := r.Context()
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	svc := revert.Service{JD: a.t.JD, Q: a.d.Q}
	plan, err := svc.Prepare(ctx, p.JigdProject, tx)
	if err != nil {
		a.failRevert(w, err)
		return
	}
	if in.DryRun {
		pre, err := svc.Rehearse(ctx, p.JigdProject, plan, u)
		switch {
		case err != nil:
			a.failRevert(w, err)
		case pre.Nothing:
			a.failRevert(w, revert.Nothing(tx))
		default:
			ok(w, revertOut{Reverts: tx, DryRun: true, Clean: len(pre.Clashes) == 0, Conflicts: clashesJSON(pre.Clashes), Zones: pre.Zones})
		}
		return
	}
	done, err := svc.Apply(ctx, p, plan, u, reason, r.Header.Get("Idempotency-Key"))
	if err != nil {
		a.failRevert(w, err)
		return
	}
	detail := map[string]any{"reverts": tx, "origen": "api", "proyecto": p.Slug}
	out := revertOut{Reverts: tx, Clean: true, Tx: done.Tx, PendingApproval: done.Pending, Approval: done.Approval}
	if done.Pending {
		detail["pending"], detail["approval"] = true, done.Approval
	} else {
		detail["tx"] = done.Tx
		out.URL = a.base(org, p) + "/cambio/" + strconv.FormatUint(done.Tx, 10)
	}
	a.au.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &org.ID, Action: "code.revert", ResourceKind: "project", ResourceID: p.ID.String(), Detail: detail, IP: c.ip}.By(c.actor))
	if a.t.OnRevert != nil {
		a.t.OnRevert(p, tx)
	}
	ok(w, out)
}

func (a *API) failRevert(w http.ResponseWriter, err error) {
	var clash *revert.ClashError
	if errors.As(err, &clash) {
		failDetails(w, http.StatusConflict, "conflict", clash.Error(), needsUpdate{Tip: clash.Tip, Conflicts: clashesJSON(clash.Clashes), Next: revert.NextStep})
		return
	}
	if e := revert.Explain(err); e != nil {
		fail(w, e.Status, e.Code, e.Msg)
		return
	}
	a.failJD(w, err)
}
