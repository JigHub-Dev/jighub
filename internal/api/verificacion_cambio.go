package api

// «Por qué me revirtieron»: `GET …/verification/why?change=N`. Lo de «por qué está rojo», pero de un @N: en qué quedó, qué
// pruebas suyas fallaron, el final del registro de la corrida que lo juzgó y con qué @N se volvió a entrar. Sin esto el
// registro solo se veía mientras el incidente seguía abierto, y revertir suele cerrarlo enseguida.

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"jighub/internal/campoerr"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/store"
)

const (
	whyRunSlack     = 5
	whyFollowupsMax = 10
)

// whyFateJSON es qué fue de un @N.
type whyFateJSON struct {
	Tx     uint64 `json:"tx"`
	Agent  string `json:"agent"`
	Motive string `json:"motive"`
	// State: reverted | suspect | green | unverified
	State    string `json:"state"`
	RevertTx uint64 `json:"revert_tx,omitempty"`
	// Summary es lo que dijo jig al revertir; de una reversión que pidió alguien, su motivo.
	Summary string `json:"summary,omitempty"`
	// Followups son los @N que dicen arreglarlo, repararlo o volver a entrarlo.
	Followups []whyChangeJSON `json:"followups"`
}

// whyFate completa out con lo de tx; contesta él, también los errores.
func (a *API) whyFate(w http.ResponseWriter, r *http.Request, c caller, org store.Organization, p store.Project, v jigd.VerifyFull, out whyRedJSON, raw string) {
	ctx := r.Context()
	tx, err := strconv.ParseUint(strings.TrimPrefix(raw, "@"), 10, 64)
	if err != nil || tx == 0 {
		failDetails(w, http.StatusBadRequest, "invalid_request", "change es un número de cambio (12 o @12).",
			campoerr.Dato{Field: "change", Expected: "un número de cambio: 12 o @12", Min: 1})
		return
	}
	show, err := a.t.JD.Show(ctx, p.JigdProject, tx)
	if err != nil {
		a.failJD(w, err)
		return
	}
	member := !out.MembersOnlyHidden
	fate := &whyFateJSON{Tx: tx, Agent: show.Agent, Motive: mensaje.Titulo(show.Motive), State: "unverified", Followups: []whyChangeJSON{}}
	out.Change = fate
	for _, l := range show.LinkSet.In {
		if (l.Kind == "fixes" || l.Kind == "reapplies" || l.Kind == "repairs") && len(fate.Followups) < whyFollowupsMax {
			fate.Followups = append(fate.Followups, whyChangeJSON{Tx: l.Tx, Agent: l.Agent, Motive: mensaje.Titulo(l.Motive)})
		}
	}

	if by, err := strconv.ParseUint(string(a.revertedNow(ctx, p, tx, show.ServerSaw.RevertedBy)), 10, 64); err == nil && by > 0 {
		fate.State, fate.RevertTx = "reverted", by
	} else if v.Green != nil && v.Green.Tx >= tx {
		fate.State = "green"
	}
	if in := v.Incident; in != nil && fate.State != "reverted" {
		for _, s := range in.Suspects {
			if s == tx {
				fate.State = "suspect"
			}
		}
	}

	for _, h := range v.Held {
		if h.Tx == tx {
			out.Held = heldRevertsOf([]jigd.Held{h})
			if h.StillRed && fate.State != "reverted" {
				fate.State = "suspect" // corrió y falló: decir «sin verificar» deja al agente esperando un verde que no llega
			}
		}
	}

	if fate.State == "reverted" {
		rv := jigd.Revert{Tx: tx, RevertTx: fate.RevertTx, Agent: show.Agent, Motive: show.Motive}
		found := false
		for _, x := range v.Reverts {
			if x.Tx == tx && x.RevertTx == fate.RevertTx {
				rv, found = x, true
			}
		}
		if found {
			fate.Summary = firstRunes(rv.Summary, whyNoteMax)
		} else {
			fate.Summary = a.whyChange(ctx, p, fate.RevertTx).Motive
			rv.Summary = fate.Summary
		}
		out.Reverts = append(out.Reverts, revertJSONOf(rv).recoverableIn(org.Slug, p.Slug, ""))
	}

	// Las pruebas y el registro son de la corrida que lo juzgó. jig no la tiene para siempre: sin ella quedan los nombres.
	seen := map[string]bool{}
	if cov, err := a.t.JD.Tests(ctx, p.JigdProject, tx); err == nil && (fate.State == "reverted" || fate.State == "suspect") {
		for _, f := range cov.Failures {
			out.Tests, seen[f.Test] = append(out.Tests, whyTestJSON{Test: f.Test, Package: f.Package, File: f.File, Line: f.Line, Flaky: f.Flaky}), true
		}
		if run := cov.FailedIn; run != nil && member {
			if out.Log, err = a.whyRunLog(r, p, run.RunID); err != nil {
				a.failJD(w, err)
				return
			}
		}
	}
	for _, rv := range out.Reverts {
		for _, name := range rv.Tests {
			if !seen[name] {
				out.Tests, seen[name] = append(out.Tests, whyTestJSON{Test: name}), true
			}
		}
	}
	out.TestsTotal = len(out.Tests)
	out.Tests = out.Tests[:min(len(out.Tests), whyTestsMax)]

	if a.checks.Checks != nil {
		list, err := a.checks.Checks.List(ctx, p.ID, tx, a.checkSight(ctx, c, p))
		if err != nil {
			a.failCheck(w, err)
			return
		}
		for _, ck := range list {
			if ck.State == "failure" || ck.State == "error" {
				out.Checks = append(out.Checks, whyCheckJSON{Tx: tx, Name: ck.Name, State: ck.State, Summary: ck.Summary, URL: ck.URL})
			}
		}
	}
	ok(w, out)
}

// whyRunLog es el final del registro de la corrida runID; nil si jig ya no lo guarda.
func (a *API) whyRunLog(r *http.Request, p store.Project, runID uint64) (*whyLogJSON, error) {
	runs, err := a.t.JD.RunsOutputFrom(r.Context(), p.JigdProject, whyRunSlack, runID+1)
	if err != nil {
		return nil, err
	}
	for _, run := range runs.Runs {
		if run.RunID != runID || run.Output == nil || *run.Output == "" {
			continue
		}
		text, cut := logTail(*run.Output, whyLogLimit(r))
		return &whyLogJSON{RunID: run.RunID, Tip: run.Tip, FinishedAt: time.UnixMilli(run.FinishedMs).UTC(), Text: text,
			Truncated: cut || len(*run.Output) >= 64<<10}, nil
	}
	return nil, nil
}
