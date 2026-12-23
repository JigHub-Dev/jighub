package api

// Un tronco por dentro (`GET …/trunks/{name}`): lo mismo que la página «ver tronco» de la web, para quien no la abre.

import (
	"net/http"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/mensaje"
)

// trunkLogLimit es cuántos cambios recientes del tronco se dan.
const trunkLogLimit = 30

type trunkRangeJSON struct {
	From uint64 `json:"from"`
	To   uint64 `json:"to"`
}

type trunkChangeJSON struct {
	// Tx es el @K de este tronco, no un @N de principal.
	Tx        uint64     `json:"tx"`
	Kind      string     `json:"kind"`
	Agent     string     `json:"agent"`
	Human     *string    `json:"human,omitempty"`
	Motive    string     `json:"motive"`
	Task      string     `json:"task,omitempty"`
	Files     int        `json:"files"`
	CreatedAt *time.Time `json:"created_at,omitempty"`
}

type trunkDetailJSON struct {
	Trunk trunkItemJSON `json:"trunk"`
	// Pending son los tramos de este tronco que faltan por injertar en PendingTo.
	Pending   []trunkRangeJSON  `json:"pending"`
	PendingTo string            `json:"pending_to,omitempty"`
	Changes   []trunkChangeJSON `json:"changes"`
	// Truncated: el tronco tiene cambios anteriores a los que salen (se recorren en `changes` con `trunk`).
	Truncated bool `json:"truncated,omitempty"`
	// LastRelease es la última versión publicada cortada en este tronco (no en principal), si hay alguna.
	LastRelease *trunkReleaseJSON `json:"last_release,omitempty"`
}

type trunkReleaseJSON struct {
	Tag string `json:"tag"`
	// Tx es el @K de este tronco donde se cortó y Unreleased cuántos entraron en él después.
	Tx         uint64 `json:"tx"`
	Unreleased uint64 `json:"unreleased"`
}

func (a *API) trunkGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	ps, err := a.rel.Principal(ctx, p)
	if err != nil {
		a.failJD(w, err)
		return
	}
	ts, _, _, err := a.rel.Trunks.List(ctx, p, ps)
	if err != nil {
		a.failTrunk(w, err)
		return
	}
	name := r.PathValue("name")
	for _, t := range ts {
		if t.Name != name {
			continue
		}
		out := trunkDetailJSON{Trunk: trunkView(t), Pending: []trunkRangeJSON{}, PendingTo: t.PendingTo, Changes: []trunkChangeJSON{}}
		for _, g := range t.Pending {
			out.Pending = append(out.Pending, trunkRangeJSON{From: g.From, To: g.To})
		}
		// De `principal`, la historia es GET …/changes, que además filtra.
		if !t.Principal && a.t.JD != nil {
			recs, err := a.t.JD.Log(jigd.WithTrunk(ctx, name), p.JigdProject, 0, 0, trunkLogLimit+1)
			if err != nil {
				a.failJD(w, err)
				return
			}
			out.Truncated = len(recs.Records) > trunkLogLimit
			for _, rec := range recs.Records[:min(len(recs.Records), trunkLogLimit)] {
				ch := trunkChangeJSON{Tx: rec.Tx, Kind: rec.IndexKind(), Agent: rec.Agent, Human: mensaje.SinCorreosP(rec.Human), Motive: mensaje.Titulo(rec.Motive), Task: rec.Task, Files: rec.Files}
				if at := rec.Time(); rec.TimeUnixMs > 0 {
					ch.CreatedAt = &at
				}
				out.Changes = append(out.Changes, ch)
			}
		}
		if !t.Principal && a.rel.Rels != nil {
			tag, tx, err := a.rel.Rels.LatestOnTrunk(ctx, p, name)
			if err != nil {
				fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las versiones del tronco.")
				return
			}
			if tag != "" {
				out.LastRelease = &trunkReleaseJSON{Tag: tag, Tx: tx, Unreleased: t.Tip - min(t.Tip, tx)}
			}
		}
		ok(w, out)
		return
	}
	fail(w, http.StatusNotFound, "not_found", "No hay un tronco llamado «"+name+"» en este proyecto.")
}
