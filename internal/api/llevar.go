package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/audit"
	"jighub/internal/averia"
	"jighub/internal/llevar"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

type graftIn struct {
	// Trunk es el tronco de destino.
	Trunk  string `json:"trunk"`
	Motive string `json:"motive,omitempty"`
	DryRun bool   `json:"dry_run,omitempty"`
	// Again repite lo que entró en el destino y allí se deshizo (`jig graft --again`).
	Again bool `json:"again,omitempty"`
}

type graftOut struct {
	Source uint64 `json:"source"`
	Trunk  string `json:"trunk"`
	DryRun bool   `json:"dry_run"`
	// Tx es el @K del tronco de destino: el nuevo, o el que ya lo traía.
	Tx  uint64 `json:"tx,omitempty"`
	URL string `json:"url,omitempty"`
	// Already dice que el destino ya lo tenía o que ya esperaba aprobación: no se aplicó otra vez.
	Already         bool   `json:"already"`
	PendingApproval bool   `json:"pending_approval"`
	Approval        string `json:"approval,omitempty"`
	// Lo que sigue solo va en un ensayo.
	BornFrom  uint64      `json:"born_from,omitempty"`
	BornTrunk string      `json:"born_trunk,omitempty"`
	CameFrom  bool        `json:"came_from,omitempty"`
	Undone    bool        `json:"undone,omitempty"`
	Nothing   bool        `json:"nothing_to_graft,omitempty"`
	Clean     bool        `json:"clean"`
	Conflicts []propClash `json:"conflicts,omitempty"`
	Zones     []string    `json:"zones,omitempty"`
	Blocked   string      `json:"blocked,omitempty"`
	// Next son las órdenes para resolver un choque desde una máquina con jig.
	Next string `json:"next,omitempty"`
}

type graftVersionJSON struct {
	Tag   string `json:"tag"`
	Tx    uint64 `json:"tx"`
	Draft bool   `json:"draft"`
}

type graftTargetJSON struct {
	Trunk    string             `json:"trunk"`
	Purpose  string             `json:"purpose"`
	Tip      uint64             `json:"tip"`
	Versions []graftVersionJSON `json:"versions"`
	// As es el @K de este tronco con el que ya llegó el cambio, directo o en cadena; BornFrom, el @N del que nació si ya lo incluía,
	// y BornTrunk, el tronco de ese @N si no es principal. CameFrom: llegó a principal desde este tronco. Undone: entró como As y
	// allí se deshizo.
	As        uint64 `json:"as,omitempty"`
	BornFrom  uint64 `json:"born_from,omitempty"`
	BornTrunk string `json:"born_trunk,omitempty"`
	CameFrom  bool   `json:"came_from,omitempty"`
	Undone    bool   `json:"undone,omitempty"`
}

type graftTargetsOut struct {
	Source     uint64             `json:"source"`
	RevertedBy uint64             `json:"reverted_by,omitempty"`
	Targets    []graftTargetJSON  `json:"targets"`
	Without    []graftVersionJSON `json:"versions_without_trunk"`
}

func graftVersionsJSON(in []llevar.Version) []graftVersionJSON {
	out := make([]graftVersionJSON, 0, len(in))
	for _, v := range in {
		out = append(out, graftVersionJSON{Tag: v.Tag, Tx: v.Tx, Draft: v.Draft})
	}
	return out
}

// La puerta de entrada no va en el servicio: aquí la aplica canEnter, con su código de error.
func (a *API) carrier() llevar.Service {
	return llevar.Service{JD: a.t.JD, Q: a.d.Q}
}

// graftSubject comprueba quién pide y sobre qué cambio: leer adónde puede ir pide lo mismo que llevarlo.
func (a *API) graftSubject(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, uint64, bool) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return org, p, 0, false
	}
	tx, good := txParam(w, r)
	if !good || !a.needLand(w, r, c, p, "change", strconv.FormatUint(tx, 10)) {
		return org, p, 0, false
	}
	return org, p, tx, true
}

// graftList dice a qué troncos se puede llevar un @N y cuáles ya lo traen.
func (a *API) graftList(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, tx, good := a.graftSubject(w, r, c)
	if !good {
		return
	}
	ov, err := a.carrier().Targets(r.Context(), p, tx, true)
	if err != nil {
		a.failGraft(w, p, tx, "", err)
		return
	}
	out := graftTargetsOut{Source: tx, RevertedBy: ov.Change.RevertedBy, Targets: make([]graftTargetJSON, 0, len(ov.Targets)), Without: graftVersionsJSON(ov.Without)}
	for _, t := range ov.Targets {
		out.Targets = append(out.Targets, graftTargetJSON{Trunk: t.Trunk, Purpose: t.Purpose, Tip: t.Tip, Versions: graftVersionsJSON(t.Versions), As: t.As, BornFrom: t.BornFrom, BornTrunk: t.BornTrunk, CameFrom: t.CameFrom, Undone: t.Undone})
	}
	ok(w, out)
}

// changeGraft lleva un @N a otro tronco con el `graft` de jig (internal/llevar), igual que la página de la web. La cabecera
// `Idempotency-Key` identifica el envío.
func (a *API) changeGraft(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, tx, good := a.graftSubject(w, r, c)
	if !good || !a.gateBlocked(w, r, c, p) {
		return
	}
	var in graftIn
	if !decodeBody(w, r, &in) {
		return
	}
	trunk, motive := strings.TrimSpace(in.Trunk), strings.TrimSpace(in.Motive)
	if trunk == "" {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Falta `trunk`: el tronco al que se lleva el cambio.")
		return
	}
	if !in.DryRun {
		if msg := llevar.CheckMotive(motive); msg != "" {
			fail(w, http.StatusUnprocessableEntity, "invalid", msg)
			return
		}
	}
	ctx := r.Context()
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return
	}
	svc := a.carrier()
	svc.Again = in.Again
	out := graftOut{Source: tx, Trunk: trunk, DryRun: in.DryRun, Clean: true}
	if in.DryRun {
		ov, err := svc.Targets(ctx, p, tx, false)
		if err != nil {
			a.failGraft(w, p, tx, trunk, err)
			return
		}
		t, found := ov.Target(trunk)
		if !found {
			a.failGraft(w, p, tx, trunk, llevar.NoTarget(trunk))
			return
		}
		pre, err := svc.Rehearse(ctx, p, tx, t, u)
		if err != nil {
			a.failGraft(w, p, tx, trunk, err)
			return
		}
		out.Tx, out.Already, out.BornFrom, out.Nothing = pre.As, pre.As > 0 || pre.Pending != "", pre.BornFrom, pre.Nothing || pre.BornFrom > 0 || pre.CameFrom
		out.BornTrunk, out.CameFrom, out.Undone = pre.BornTrunk, pre.CameFrom, pre.Undone
		out.PendingApproval, out.Approval = pre.Pending != "", pre.Pending
		out.Clean, out.Conflicts, out.Zones = len(pre.Clashes) == 0, clashesJSON(pre.Clashes), pre.Zones
		if !out.Clean {
			out.Next = llevar.NextSteps(p.JigdProject, trunk, tx, motive)
		}
		if a.gate != nil {
			if v := a.gate.PuedeEntrar(ctx, c.actor, p); v != nil {
				out.Blocked = v.Motivo
			}
		}
		if out.Blocked == "" {
			if out.Blocked, err = svc.Frozen(ctx, p, trunk); err != nil {
				a.failGraft(w, p, tx, trunk, err)
				return
			}
		}
		ok(w, out)
		return
	}
	if !a.canEnter(w, r, c, p) {
		return
	}
	averia.KeyProtects(w) // la clave va a jig
	done, err := svc.Apply(ctx, c.actor, p, tx, trunk, u, motive, r.Header.Get("Idempotency-Key"))
	if err != nil {
		a.failGraft(w, p, tx, trunk, err)
		return
	}
	out.Tx, out.Already, out.PendingApproval, out.Approval = done.Tx, done.Already, done.Pending, done.Approval
	if done.Pending {
		out.Zones, out.Next = a.heldNext(ctx, c, p, trunk, done.Approval)
	}
	if done.Tx > 0 { // la numeración es la del tronco de destino: se abre como comparación
		out.URL = ui.TrunkChangeHref(a.base(org, p), trunk, done.Tx)
	}
	if !done.Already {
		detail := map[string]any{"source": tx, "trunk": trunk, "origen": "api", "proyecto": p.Slug}
		if in.Again {
			detail["repetido"] = true
		}
		if done.Pending {
			detail["pending"], detail["approval"] = true, done.Approval
		} else {
			detail["as"] = done.Tx
		}
		a.au.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &org.ID, Action: "code.graft", ResourceKind: "project", ResourceID: p.ID.String(), Detail: detail, IP: c.ip}.By(c.actor))
	}
	if a.t.OnGraft != nil {
		a.t.OnGraft(p, tx)
	}
	ok(w, out)
}

func (a *API) failGraft(w http.ResponseWriter, p store.Project, tx uint64, trunk string, err error) {
	var clash *llevar.ClashError
	if errors.As(err, &clash) {
		failDetails(w, http.StatusConflict, "conflict", clash.Error(),
			needsUpdate{Tip: clash.Tip, Conflicts: clashesJSON(clash.Clashes), Next: llevar.NextSteps(p.JigdProject, trunk, tx, "")})
		return
	}
	if e := llevar.Explain(err); e != nil {
		fail(w, e.Status, e.Code, e.Msg)
		return
	}
	a.failJD(w, err)
}
