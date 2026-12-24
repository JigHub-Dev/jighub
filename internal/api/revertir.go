package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/averia"
	"jighub/internal/revert"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

type revertIn struct {
	Motive string `json:"motive,omitempty"`
	DryRun bool   `json:"dry_run,omitempty"`
	// Trunk es el tronco de versión de `tx`; sin él, principal.
	Trunk string `json:"trunk,omitempty"`
	// AllowMassDelete confirma una reversión que jig frena por borrar mucho (409 `mass_delete`).
	AllowMassDelete bool `json:"allow_mass_delete,omitempty"`
}

// revertBraked son los `error.details` de un 409 `mass_delete`: las cifras de jig y el campo que lo confirma.
type revertBraked struct {
	revert.MassDelete
	Set map[string]any `json:"set"`
}

type revertOut struct {
	Reverts uint64 `json:"reverts"`
	// Trunk es el tronco de versión donde se revierte; no va en principal.
	Trunk string `json:"trunk,omitempty"`
	// Tx es el cambio nuevo; no va en un ensayo ni si una zona protegida lo retuvo.
	Tx              uint64 `json:"tx,omitempty"`
	URL             string `json:"url,omitempty"`
	PendingApproval bool   `json:"pending_approval"`
	Approval        string `json:"approval,omitempty"`
	DryRun          bool   `json:"dry_run"`
	// Clean dice que la reversión entra sin chocar; si no, Conflicts dice dónde.
	Clean     bool        `json:"clean"`
	Conflicts []propClash `json:"conflicts,omitempty"`
	// Zones son las zonas protegidas que retendrían el cambio (en un ensayo) o que lo retienen.
	Zones []string `json:"zones,omitempty"`
	// Next va con pending_approval: quién decide y qué hacer.
	Next string `json:"next,omitempty"`
	// MassDeleteFiles va en un ensayo que jig frena por borrar mucho: cuántos archivos borra. Confirmarlo pide `allow_mass_delete`.
	MassDeleteFiles int `json:"mass_delete_files,omitempty"`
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
	trunk, err := revert.VersionTrunk(ctx, a.t.JD, p.JigdProject, in.Trunk)
	if err != nil {
		a.failRevert(w, err)
		return
	}
	svc := revert.Service{JD: a.t.JD, Q: a.d.Q, Trunk: trunk}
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
			out := revertOut{Reverts: tx, Trunk: trunk, DryRun: true, Clean: len(pre.Clashes) == 0, Conflicts: clashesJSON(pre.Clashes), Zones: pre.Zones}
			if pre.Mass != nil {
				out.MassDeleteFiles = pre.Mass.Deleted
			}
			ok(w, out)
		}
		return
	}
	averia.KeyProtects(w) // la clave va a jig
	done, err := svc.Apply(ctx, p, plan, u, reason, r.Header.Get("Idempotency-Key"), in.AllowMassDelete)
	if err != nil {
		a.failRevert(w, err)
		return
	}
	detail := map[string]any{"reverts": tx, "origen": "api", "proyecto": p.Slug}
	if trunk != "" {
		detail["tronco"] = trunk
	}
	out := revertOut{Reverts: tx, Trunk: trunk, Clean: true, Tx: done.Tx, PendingApproval: done.Pending, Approval: done.Approval}
	if done.Pending {
		detail["pending"], detail["approval"] = true, done.Approval
		out.Zones, out.Next = a.heldNext(ctx, c, p, trunk, done.Approval)
		out.URL = a.base(org, p) + "/aprobaciones"
	} else {
		detail["tx"] = done.Tx
		out.URL = a.revertURL(a.base(org, p), trunk, done.Tx)
	}
	a.au.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &org.ID, Action: "code.revert", ResourceKind: "project", ResourceID: p.ID.String(), Detail: detail, IP: c.ip}.By(c.actor))
	a.reverted(p, trunk, tx)
	ok(w, out)
}

// revertURL es la página del cambio que quedó; la numeración de un tronco de versión es suya y se abre como comparación.
func (a *API) revertURL(base, trunk string, tx uint64) string {
	if trunk != "" {
		return ui.TrunkChangeHref(base, trunk, tx)
	}
	return base + "/cambio/" + strconv.FormatUint(tx, 10)
}

// reverted avisa a la web de que olvide lo guardado. En un tronco de versión cambia además qué troncos traen cada cambio.
func (a *API) reverted(p store.Project, trunk string, tx uint64) {
	switch {
	case trunk != "" && a.t.OnGraft != nil:
		a.t.OnGraft(p, tx)
	case trunk == "" && a.t.OnRevert != nil:
		a.t.OnRevert(p, tx)
	}
}

func (a *API) failRevert(w http.ResponseWriter, err error) {
	var clash *revert.ClashError
	if errors.As(err, &clash) {
		failDetails(w, http.StatusConflict, "conflict", clash.Error(), needsUpdate{Tip: clash.Tip, Conflicts: clashesJSON(clash.Clashes), Next: revert.NextStep})
		return
	}
	if errors.Is(err, revert.ErrChanged) {
		failConflict(w, revert.ErrChanged.Code, err)
		return
	}
	var mass *revert.MassDeleteError
	if errors.As(err, &mass) {
		failDetails(w, http.StatusConflict, "mass_delete", mass.Error(), revertBraked{MassDelete: mass.MassDelete, Set: map[string]any{"allow_mass_delete": true}})
		return
	}
	if e := revert.Explain(err); e != nil {
		fail(w, e.Status, e.Code, e.Msg)
		return
	}
	a.failJD(w, err)
}
