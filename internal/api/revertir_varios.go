package api

import (
	"context"
	"net/http"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/averia"
	"jighub/internal/revert"
	"jighub/internal/store"
)

type revertManyIn struct {
	// Changes son los @N y rangos: «@12 @15 @20..@23».
	Changes string `json:"changes"`
	Motive  string `json:"motive,omitempty"`
	DryRun  bool   `json:"dry_run,omitempty"`
	// Seen es el `seen` de un ensayo: si ya no vale, no se revierte nada.
	Seen string `json:"seen,omitempty"`
	// Trunk es el tronco de versión de esos @N; sin él, principal.
	Trunk string `json:"trunk,omitempty"`
	// AllowMassDelete confirma reversiones que jig frena por borrar mucho (409 `mass_delete`).
	AllowMassDelete bool `json:"allow_mass_delete,omitempty"`
}

type revertStepFile struct {
	Path string `json:"path"`
	Op   string `json:"op"` // lo que hizo el cambio: add | modify | delete
}

type revertStepLater struct {
	Tx     uint64   `json:"tx"`
	Motive string   `json:"motive"`
	Paths  []string `json:"paths"`
}

type revertStep struct {
	Tx     uint64 `json:"tx"`
	State  string `json:"state"`
	Motive string `json:"motive"`
	Agent  string `json:"agent"`
	// NewTx es el cambio nuevo que lo revirtió.
	NewTx    uint64           `json:"new_tx,omitempty"`
	URL      string           `json:"url,omitempty"`
	Approval string           `json:"approval,omitempty"`
	Files    []revertStepFile `json:"files,omitempty"`
	// Later son los cambios posteriores que tocan los mismos archivos y que no van en el lote.
	Later []revertStepLater `json:"later,omitempty"`
	// Shared son los del lote que tocan los mismos archivos y se revierten antes.
	Shared    []uint64    `json:"shared,omitempty"`
	Conflicts []propClash `json:"conflicts,omitempty"`
	// Unknown son las rutas de las que no se sabe si chocarán hasta revertir los de Shared.
	Unknown []string `json:"unknown,omitempty"`
	Zones   []string `json:"zones,omitempty"`
	// Next va con `pending`: qué hacer.
	Next string `json:"next,omitempty"`
	// WaitsFor es el cambio del lote que quedará esperando aprobación y del que este depende.
	WaitsFor uint64 `json:"waits_for,omitempty"`
	// By es el cambio que ya lo revirtió, con el que se anula o por el que no se intentó.
	By     uint64 `json:"by,omitempty"`
	Reason string `json:"reason,omitempty"`
	// MassDeleteFiles va si jig frena esta reversión por borrar mucho: cuántos archivos borra. Confirmarla pide `allow_mass_delete`.
	MassDeleteFiles int `json:"mass_delete_files,omitempty"`
}

type revertManyOut struct {
	// Trunk es el tronco de versión del lote; no va en principal.
	Trunk   string       `json:"trunk,omitempty"`
	DryRun  bool         `json:"dry_run"`
	Changes []revertStep `json:"changes"`
	// Blocker dice por qué el lote no se puede confirmar (solo en un ensayo).
	Blocker string `json:"blocker,omitempty"`
	Seen    string `json:"seen,omitempty"`
	// Reverted, Pending y NotReverted cuentan lo que pasó (no van en un ensayo).
	Reverted    int `json:"reverted"`
	Pending     int `json:"pending"`
	NotReverted int `json:"not_reverted"`
}

func (a *API) revertSteps(base string, b revert.Batch) []revertStep {
	out := make([]revertStep, len(b.Steps))
	for i, s := range b.Steps {
		st := revertStep{Tx: s.Tx, State: s.State, Motive: s.Motive, Agent: s.Agent, NewTx: s.New, Approval: s.Approval, Shared: s.Shared,
			Conflicts: clashesJSON(s.Clashes), Unknown: s.Unknown, Zones: s.Zones, WaitsFor: s.Waits, By: s.By, Reason: s.Note}
		if s.New != 0 {
			st.URL = a.revertURL(base, b.Trunk, s.New)
		}
		if s.Mass != nil && s.State == revert.StepRevert {
			st.MassDeleteFiles = s.Mass.Deleted
		}
		for _, f := range s.Files {
			st.Files = append(st.Files, revertStepFile{Path: f.Path, Op: f.Op})
		}
		for _, l := range s.Later {
			st.Later = append(st.Later, revertStepLater{Tx: l.Tx, Motive: l.Motive, Paths: l.Paths})
		}
		out[i] = st
	}
	return out
}

// heldSteps pone en los que esperan aprobación lo mismo que dice revertir uno: la zona y qué hacer.
func (a *API) heldSteps(ctx context.Context, c caller, p store.Project, trunk string, steps []revertStep) []revertStep {
	for i := range steps {
		if steps[i].State != revert.StepPending {
			continue
		}
		zones, next := a.heldNext(ctx, c, p, trunk, steps[i].Approval)
		if len(steps[i].Zones) == 0 {
			steps[i].Zones = zones
		}
		steps[i].Next = next
	}
	return steps
}

// revertMany revierte varios @N de principal (internal/revert), igual que la página «Revertir varios» de la web, con los mismos
// permisos que revertir uno. La cabecera `Idempotency-Key` identifica el envío.
func (a *API) revertMany(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good || !a.needLand(w, r, c, p, "project", p.ID.String()) || !a.gateBlocked(w, r, c, p) {
		return
	}
	var in revertManyIn
	if !decodeBody(w, r, &in) {
		return
	}
	txs, err := revert.ParseSelection(in.Changes)
	if err != nil {
		a.failRevert(w, err)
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
	if in.DryRun {
		b, err := svc.PreviewMany(ctx, p, txs, u)
		if err != nil {
			a.failRevert(w, err)
			return
		}
		ok(w, revertManyOut{Trunk: trunk, DryRun: true, Changes: a.heldSteps(ctx, c, p, trunk, a.revertSteps(a.base(org, p), b)), Blocker: b.Blocker(), Seen: b.Seen()})
		return
	}
	averia.KeyProtects(w) // la clave va a jig
	b, err := svc.ApplyMany(ctx, p, u, revert.ManyInput{
		Txs: txs, Reason: reason, Key: r.Header.Get("Idempotency-Key"), Seen: in.Seen, AllowMassDelete: in.AllowMassDelete,
		Done: func(s revert.Step) {
			detail := map[string]any{"reverts": s.Tx, "origen": "api", "proyecto": p.Slug, "lote": len(txs)}
			if trunk != "" {
				detail["tronco"] = trunk
			}
			if s.State == revert.StepPending {
				detail["pending"], detail["approval"] = true, s.Approval
			} else {
				detail["tx"] = s.New
			}
			a.au.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &org.ID, Action: "code.revert", ResourceKind: "project", ResourceID: p.ID.String(), Detail: detail, IP: c.ip}.By(c.actor))
			a.reverted(p, trunk, s.Tx)
		},
	})
	if err != nil {
		a.failRevert(w, err)
		return
	}
	ok(w, revertManyOut{Trunk: trunk, Changes: a.heldSteps(ctx, c, p, trunk, a.revertSteps(a.base(org, p), b)), Reverted: b.Count(revert.StepReverted), Pending: b.Count(revert.StepPending),
		NotReverted: b.Count(revert.StepFailed) + b.Count(revert.StepNotTried) + b.Count(revert.StepWaiting)})
}
