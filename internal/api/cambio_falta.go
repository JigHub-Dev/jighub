package api

// `GET …/changes/{tx}/missing`: qué le falta a un @N de principal, en una llamada: verificación, comprobaciones, reparos,
// hilos, revisiones pedidas y entornos. Es el «falta» de las propuestas para lo que ya entró. Nada de esto bloquea el tronco.

import (
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/deployments"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

type missingEnvJSON struct {
	Environment string `json:"environment"`
	Has         bool   `json:"has"`
}

type changeMissingJSON struct {
	Tx uint64 `json:"tx"`
	// Verification: green | pending | suspect | reverted | off | declared (subido con jig: ni probado aquí ni pendiente)
	Verification  string   `json:"verification"`
	GreenTx       uint64   `json:"green_tx,omitempty"`
	RevertTx      uint64   `json:"revert_tx,omitempty"`
	FailedChecks  []string `json:"failed_checks"`
	PendingChecks []string `json:"pending_checks"`
	OpenConcerns  int      `json:"open_concerns"`
	OpenThreads   int      `json:"open_threads"` // hilos sobre líneas sin resolver
	// ReviewsWaiting: a quién se pidió revisión y no ha contestado. Reviewed: una persona le dio el visto.
	ReviewsWaiting []string `json:"reviews_waiting"`
	Reviewed       bool     `json:"reviewed"`
	Release        string   `json:"release,omitempty"` // la primera versión publicada que lo incluye
	// Environments solo va para miembros.
	Environments []missingEnvJSON `json:"environments"`
	// Missing es lo que queda, en frases; vacío: nada pendiente.
	Missing []string `json:"missing"`
	// Incomplete: lo que no se pudo leer; ahí, no salir en missing no quiere decir que esté hecho.
	Incomplete []string `json:"incomplete"`
	declaredMarksJSON
}

func (a *API) changeMissing(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	ctx := r.Context()
	show, err := a.t.JD.Show(ctx, p.JigdProject, tx)
	if err != nil {
		a.failJD(w, err)
		return
	}
	v, err := a.t.JD.VerifyFull(ctx, p.JigdProject)
	if err != nil {
		a.failJD(w, err)
		return
	}
	out := changeMissingJSON{Tx: tx, Verification: "pending", FailedChecks: []string{}, PendingChecks: []string{},
		ReviewsWaiting: []string{}, Environments: []missingEnvJSON{}, Missing: []string{}, Incomplete: []string{}}
	unread := func(what string, err error) {
		slog.WarnContext(ctx, "api: qué falta a un cambio, fuente sin leer", "fuente", what, "proyecto", p.Slug, "error", err)
		out.Incomplete = append(out.Incomplete, what)
	}

	if v.Green != nil {
		out.GreenTx = v.Green.Tx
	}
	var own changeJSON
	own.declare(show.Record)
	out.declaredMarksJSON = own.marks()
	said := string(a.revertedNow(ctx, p, tx, show.ServerSaw.RevertedBy))
	switch by, _ := strconv.ParseUint(said, 10, 64); {
	case by > 0:
		out.Verification, out.RevertTx = "reverted", by
	case show.Declared(): // antes que el verde: lo declarado nunca sale como probado
		out.Verification = stateDeclared
	case !v.Enabled:
		out.Verification = "off"
	case out.GreenTx >= tx:
		out.Verification = "green"
	}
	if in := v.Incident; in != nil && out.Verification == "pending" {
		for _, s := range in.Suspects {
			if s == tx {
				out.Verification = "suspect"
			}
		}
	}

	for _, h := range v.Held {
		if h.Tx == tx && h.StillRed && out.Verification == "pending" {
			out.Verification = "suspect"
		}
	}

	if a.checks.Checks != nil {
		list, err := a.checks.Checks.List(ctx, p.ID, tx, a.checkSight(ctx, c, p))
		if err != nil {
			unread("comprobaciones", err)
		}
		for _, ck := range list {
			switch ck.State {
			case "failure", "error":
				out.FailedChecks = append(out.FailedChecks, ck.Name)
			case "pending":
				out.PendingChecks = append(out.PendingChecks, ck.Name)
			}
		}
	}

	reviews, err := a.t.Reviews.List(ctx, cp, tx)
	if err != nil {
		unread("revisiones", err)
	}
	for _, x := range reviews {
		switch {
		case x.Open:
			out.OpenConcerns++
		case x.State == "ok" && !x.AgentKind && x.WithdrawnAt == nil:
			out.Reviewed = true
		}
	}
	asked, err := a.t.Reviews.Requests(ctx, cp, tx)
	if err != nil {
		unread("revisiones pedidas", err)
	}
	for _, x := range asked {
		if x.Pending() {
			out.ReviewsWaiting = append(out.ReviewsWaiting, x.Name)
		}
	}
	threads, err := a.d.Q.CountOpenLandThreads(ctx, store.CountOpenLandThreadsParams{ProjectID: p.ID, SubjectKey: strconv.FormatUint(tx, 10)})
	if err != nil {
		unread("hilos", err)
	}
	out.OpenThreads = int(threads)

	rows, err := a.d.Q.ReleasesContaining(ctx, store.ReleasesContainingParams{ProjectID: p.ID, Since: int64(tx)})
	if err != nil {
		unread("versiones", err)
	}
	reverts, err := a.d.Q.RevertsFrom(ctx, store.RevertsFromParams{ProjectID: p.ID, Since: int64(tx)})
	if err != nil {
		unread("versiones", err)
		rows = nil
	}
	for _, row := range rows {
		upTo := row.Tx
		if row.Trunk != trunks.Principal {
			upTo = row.BaseTx
		}
		if !deployments.Undone(reverts, tx, uint64(upTo)) {
			out.Release = row.Tag
			break
		}
	}

	if a.dep.Deployments != nil && a.member(ctx, c, p) {
		envs, err := a.dep.Deployments.Environments(ctx, p)
		if err != nil {
			unread("entornos", err)
		}
		where, err := a.dep.Deployments.Where(ctx, p, tx)
		if err != nil {
			unread("entornos", err)
			envs = nil
		}
		has := map[string]bool{}
		for _, x := range where {
			has[x.Environment] = !x.Reverted
		}
		for _, e := range envs {
			if !e.Removed {
				out.Environments = append(out.Environments, missingEnvJSON{Environment: e.Name, Has: has[e.Name]})
			}
		}
	}
	out.Missing = missingOf(out)
	w.Header().Set("Cache-Control", "no-store")
	ok(w, out)
}

// missingOf pone en frases lo que queda. De un cambio revertido lo primero es eso: lo demás ya no le toca.
func missingOf(x changeMissingJSON) []string {
	n := strconv.FormatUint(x.Tx, 10)
	out := []string{}
	switch x.Verification {
	case "reverted":
		return []string{"Se revirtió en @" + strconv.FormatUint(x.RevertTx, 10) + ": hay que corregirlo y volver a entrarlo (por qué: verification/why?change=" + n + ")."}
	case "suspect":
		out = append(out, "Está entre los sospechosos de un rojo.")
	case "pending":
		out = append(out, "El verificador aún no llegó (verde hasta @"+strconv.FormatUint(x.GreenTx, 10)+").")
	}
	if len(x.FailedChecks) > 0 {
		out = append(out, "Comprobaciones que fallan: "+strings.Join(x.FailedChecks, ", ")+".")
	}
	if len(x.PendingChecks) > 0 {
		out = append(out, "Comprobaciones sin terminar: "+strings.Join(x.PendingChecks, ", ")+".")
	}
	if x.OpenConcerns > 0 {
		out = append(out, "Reparos abiertos: "+strconv.Itoa(x.OpenConcerns)+" (los cierra quien los puso).")
	}
	if x.OpenThreads > 0 {
		out = append(out, "Hilos sin resolver: "+strconv.Itoa(x.OpenThreads)+".")
	}
	if len(x.ReviewsWaiting) > 0 {
		out = append(out, "Falta la revisión que se pidió a "+strings.Join(x.ReviewsWaiting, ", ")+".")
	}
	var not []string
	for _, e := range x.Environments {
		if !e.Has {
			not = append(not, e.Environment)
		}
	}
	if len(not) > 0 {
		out = append(out, "Aún no está en: "+strings.Join(not, ", ")+".")
	}
	return out
}

func init() {
	docs["GET "+projectGroup+"/changes/{tx}/missing"] = opDoc{Tag: tTronco, Summary: "Qué le falta a un cambio", Public: true, Perm: authz.ProjectRead, Resp: changeMissingJSON{},
		Desc: "De un `@N` de principal, en una sola respuesta: en qué quedó la verificación, las comprobaciones que fallan o no terminaron, los reparos abiertos, los hilos sin resolver, las revisiones pedidas sin contestar, la primera versión que lo incluye y, solo a miembros, los entornos. `missing` lo resume en frases; vacío, nada pendiente. La revisión después de entrar nunca bloquea el tronco."}
}
