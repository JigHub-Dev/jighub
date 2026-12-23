package api

// `GET …/changes/{tx}/releases`: dónde está ya un @N de principal, lo que la web enseña como «Desde v1.4» y «Entornos». En qué
// versión publicada salió, qué troncos de versión lo tienen y, para miembros, en qué entornos está.

import (
	"log/slog"
	"math"
	"net/http"
	"net/url"

	"jighub/internal/deployments"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

type shippedInJSON struct {
	Tag string `json:"tag"`
	Tx  uint64 `json:"tx"`
	// Trunk va cuando la versión se cortó en el tronco de una versión: Tx es un @N de él.
	Trunk      string `json:"trunk,omitempty"`
	Prerelease bool   `json:"prerelease"`
	URL        string `json:"url"`
}

type shippedTrunkJSON struct {
	Trunk string `json:"trunk"`
	Has   bool   `json:"has"`
	// As es el @K del tronco con el que se le llevó; BornFrom, el @N del que nació si ya lo incluía, y BornTrunk, de qué tronco es
	// ese @N cuando no es principal.
	As        uint64 `json:"as,omitempty"`
	BornFrom  uint64 `json:"born_from,omitempty"`
	BornTrunk string `json:"born_trunk,omitempty"`
	// CameFrom dice que el cambio llegó a principal desde este tronco.
	CameFrom bool `json:"came_from,omitempty"`
}

type shippedEnvJSON struct {
	Environment string `json:"environment"`
	// Reverted: lo desplegado allí ya incluye la reversión. StillOn: revertido en el tronco, pero allí sigue puesto.
	Reverted bool `json:"reverted"`
	StillOn  bool `json:"still_on"`
}

type shippedJSON struct {
	Tx       uint64 `json:"tx"`
	Reverted bool   `json:"reverted"`
	// First es la primera versión publicada que lo incluye; Stable, la primera que además no es preliminar.
	First  *shippedInJSON     `json:"first,omitempty"`
	Stable *shippedInJSON     `json:"stable,omitempty"`
	Trunks []shippedTrunkJSON `json:"trunks"`
	// Environments solo va para miembros.
	Environments []shippedEnvJSON `json:"environments,omitempty"`
	// Incomplete: no se pudo leer alguna parte (los troncos o los entornos).
	Incomplete bool `json:"incomplete,omitempty"`
}

func (a *API) changeShipped(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	ctx := r.Context()
	ps, err := a.rel.Principal(ctx, p)
	if err != nil {
		a.failJD(w, err)
		return
	}
	if tx > ps.Tip {
		fail(w, http.StatusNotFound, "not_found", "Ese cambio no existe.")
		return
	}
	reverts, err := a.d.Q.RevertsFrom(ctx, store.RevertsFromParams{ProjectID: p.ID, Since: int64(tx)})
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el tronco.")
		return
	}
	out := shippedJSON{Tx: tx, Reverted: deployments.Undone(reverts, tx, math.MaxInt64), Trunks: []shippedTrunkJSON{}}
	ts, _, _, err := a.rel.Trunks.List(ctx, p, ps)
	var chain *trunks.Chain
	var where map[string]trunks.Presence
	if err == nil {
		chain = a.rel.Trunks.Chain(p, ts)
		where, err = chain.Where(ctx, tx)
	}
	if err != nil {
		slog.WarnContext(ctx, "api: no se pudieron leer los troncos de un cambio", "proyecto", p.Slug, "error", err)
		out.Incomplete = true
	} else {
		out.Trunks = shippedTrunks(ts, where)
	}
	found, err := a.rel.Rels.Containing(ctx, p, tx, chain, func(upTo uint64) bool { return !deployments.Undone(reverts, tx, upTo) })
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las versiones.")
		return
	}
	if found.TrunkErr != nil {
		slog.WarnContext(ctx, "api: no se pudo saber de las versiones de un tronco", "proyecto", p.Slug, "error", found.TrunkErr)
		out.Incomplete = true
	}
	base := a.base(org, p)
	shipped := func(r *store.ReleasesContainingRow) *shippedInJSON {
		if r == nil {
			return nil
		}
		trunk := ""
		if r.Trunk != trunks.Principal {
			trunk = r.Trunk
		}
		return &shippedInJSON{Tag: r.Tag, Tx: uint64(r.Tx), Trunk: trunk, Prerelease: r.Prerelease, URL: base + "/versiones/" + url.PathEscape(r.Tag)}
	}
	out.First, out.Stable = shipped(found.First), shipped(found.Stable)
	if a.dep.Deployments != nil && a.member(ctx, c, p) {
		envs, err := a.dep.Deployments.Where(ctx, p, tx)
		if err != nil {
			slog.WarnContext(ctx, "api: no se pudieron leer los entornos de un cambio", "proyecto", p.Slug, "error", err)
			out.Incomplete = true
		}
		for _, e := range envs {
			out.Environments = append(out.Environments, shippedEnvJSON{Environment: e.Environment, Reverted: e.Reverted, StillOn: e.StillOn})
		}
	}
	ok(w, out)
}

// shippedTrunks dice, de cada tronco de versión, si tiene el cambio; where es dónde lo encontró trunks.Chain. Uno cerrado solo
// sale si lo tiene.
func shippedTrunks(ts []trunks.Trunk, where map[string]trunks.Presence) []shippedTrunkJSON {
	out := []shippedTrunkJSON{}
	for _, t := range ts {
		if t.Principal || trunks.ProposalOf(t.Name) > 0 {
			continue
		}
		w, has := where[t.Name]
		if has || t.State != "closed" {
			out = append(out, shippedTrunkJSON{Trunk: t.Name, Has: has, As: w.As, BornFrom: w.BornFrom, BornTrunk: w.BornTrunk, CameFrom: w.CameFrom})
		}
	}
	return out
}
