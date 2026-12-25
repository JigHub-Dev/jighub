package api

// Resumen de revisión (docs/diseno/RESUMEN-DE-REVISION.md): por archivo, líneas, definiciones tocadas y señales de riesgo, para
// revisar sin leer el diff entero.
//
//	GET …/changes/{tx}/review-summary?trunk=
//	GET …/compare/review-summary?from=&to=&trunk= (o from_trunk y to_trunk)
//	GET …/comparison/review-summary?with=&at=&with_at=&trunk=&with_trunk=
//	GET …/proposals/{n}/review-summary?since=

import (
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/comparar"
	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/resumenrev"
	"jighub/internal/resumenrev/cargar"
	"jighub/internal/store"
	"jighub/internal/trunks"
)

const summaryDesc = "Por archivo: operación, líneas +/-, `definitions` (`added`, `removed`, `moved`, `signature` o `changed`, también las privadas) y `risks`: `zone` (zona protegida de hoy), `policy` (cambia `jig.toml` o `CODEOWNERS`), `no_tests` (código sin tocar ninguna prueba de su paquete o módulo, por nombres), `test_removed`, `hidden_chars`, `binary`, `lockfile`, `generated` y `not_analyzed`. Lee por dentro hasta 60 archivos y 8 MB y da fila a 300; lo que no, lo dice. `owners` es el `CODEOWNERS` de antes del cambio."

func init() {
	docs["GET "+projectGroup+"/changes/{tx}/review-summary"] = opDoc{Tag: tTronco, Summary: "Resumen de revisión de un cambio", Public: true, Perm: authz.ProjectRead, Resp: resumenrev.ReviewDigest{}, Query: []Param{pReadTrunk}, Desc: summaryDesc}
	docs["GET "+projectGroup+"/compare/review-summary"] = opDoc{Tag: tTronco, Summary: "Resumen de revisión entre dos puntos del tronco", Public: true, Perm: authz.ProjectRead, Resp: resumenrev.ReviewDigest{},
		Query: []Param{{Name: "from", In: "query", Type: "integer", Required: true, Desc: "Cambio de partida."}, {Name: "to", In: "query", Type: "integer", Required: true, Desc: "Cambio de llegada (mayor que `from` si son del mismo tronco)."}, pReadTrunk,
			{Name: "from_trunk", In: "query", Type: "string", Desc: "Tronco de `from`, si no es el de `to` (sin él, `trunk` o `principal`)."}, {Name: "to_trunk", In: "query", Type: "string", Desc: "Tronco de `to` (sin él, `trunk` o `principal`)."}},
		Desc: "La diferencia neta entre `from` y `to`, resumida. Con `from_trunk` y `to_trunk` distintos, entre dos troncos: `owners` es el `CODEOWNERS` de `from` y las zonas solo se saben si `to` es de `principal`. " + summaryDesc}
	docs[comparisonSummaryRoute] = opDoc{Tag: tProys, Summary: "Resumen de revisión de la comparación con otro proyecto", Perm: authz.ProjectRead, Resp: resumenrev.ReviewDigest{},
		Desc: "Lo que tiene este proyecto (`to`) respecto de `with` (`from`), con los permisos y el recorrido de `comparison`. `owners` y las zonas son los de `with`, donde entraría lo que se le proponga. Las líneas se cuentan solo en los archivos que se leen, y lo que falte va en `truncated`; lo que parece una clave va tapado. " + summaryDesc,
		Query: []Param{
			{Name: "with", In: "query", Type: "string", Desc: "El otro proyecto, `organización/proyecto`. Sin él, el original si este es un derivado."},
			{Name: "trunk", In: "query", Type: "string", Desc: "El tronco de este proyecto; sin él, principal."},
			{Name: "with_trunk", In: "query", Type: "string", Desc: "El tronco de `with`; sin él, principal."},
			{Name: "at", In: "query", Type: "integer", Desc: "El `@N` de este proyecto; sin él, su punta."},
			{Name: "with_at", In: "query", Type: "integer", Desc: "El `@N` de `with`; sin él, su punta."},
		}}
	docs["GET "+projectGroup+"/proposals/{number}/review-summary"] = opDoc{Tag: tProps, Summary: "Resumen de revisión de una propuesta", Perm: authz.ProjectRead, Resp: resumenrev.ReviewDigest{},
		Query: []Param{{Name: "since", In: "query", Type: "string", Desc: "Solo lo que cambió desde esa versión: su número o `review`, la última que revisaste."}},
		Desc:  "La versión actual contra su base. Como comparar versiones, pide token porque lee la base de jig. Con `since`, de esa versión a la actual, con las señales de ese tramo; `mixed` marca los archivos que además cambió el tronco, `since=review` sin ninguna revisión tuya responde 409 `no_review` y, si se borró la copia guardada, 410 `gone`. " + summaryDesc}
}

const comparisonSummaryRoute = comparisonRoute + "/review-summary"

// readsPrincipal dice si la petición lee del principal, el único tronco del que se saben las zonas.
func readsPrincipal(r *http.Request) bool {
	t := strings.TrimSpace(r.URL.Query().Get("trunk"))
	return t == "" || t == trunks.Principal
}

func (a *API) changeReviewSummary(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	r = readTrunk(r)
	tx, good := txParam(w, r)
	if !good {
		return
	}
	if r, good = a.heavy(w, r, diffMemory); !good {
		return
	}
	out, err := cargar.Change(r.Context(), a.reads(p), p.JigdProject, tx, readsPrincipal(r))
	if err != nil {
		a.failJD(w, err)
		return
	}
	okDiff(w, out)
}

func (a *API) compareReviewSummary(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	r = readTrunk(r)
	fromTrunk, toTrunk := compareSides(r) // comparar_troncos.go
	cross := fromTrunk != toTrunk
	if !cross { // marcadores_ref.go
		named, good := a.markerRefs(w, r.WithContext(jigd.WithTrunk(r.Context(), fromTrunk)), p, "from", "to")
		if !good {
			return
		}
		r = named
	}
	num := func(k string) (uint64, bool) {
		n, err := strconv.ParseUint(strings.TrimPrefix(r.URL.Query().Get(k), "@"), 10, 63)
		return n, err == nil && n > 0
	}
	from, ok1 := num("from")
	to, ok2 := num("to")
	if !ok1 || !ok2 || !cross && from >= to {
		fail(w, http.StatusBadRequest, "invalid_request", "Pasa from y to como números de cambio, con from menor que to.")
		return
	}
	if cross && !crossNames(w, fromTrunk, toTrunk) {
		return
	}
	if r, good = a.heavy(w, r, diffMemory); !good {
		return
	}
	var out resumenrev.ReviewDigest
	var err error
	if cross {
		out, err = cargar.Cross(r.Context(), a.reads(p), p.JigdProject, cargar.Point{Trunk: fromTrunk, Tx: from}, cargar.Point{Trunk: toTrunk, Tx: to})
	} else {
		out, err = cargar.Range(jigd.WithTrunk(r.Context(), fromTrunk), a.reads(p), p.JigdProject, from, to, fromTrunk == trunks.Principal)
	}
	if err != nil {
		a.failJD(w, err)
		return
	}
	okDiff(w, out)
}

func (a *API) comparisonReviewSummary(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta instalación no ofrece esta operación por la API.")
		return
	}
	q := r.URL.Query()
	at, withAt, good := comparisonAt(w, q)
	if !good {
		return
	}
	// Los dos permisos, antes de leer nada de jig.
	with, err := a.comparisonWith(r.Context(), q, p, c)
	if err != nil {
		a.failComparison(w, err)
		return
	}
	if r, good = a.heavy(w, r, diffMemory); !good {
		return
	}
	pair, err := a.comparisonPair(r.Context(), q, comparar.Target{Org: org, Project: p}, with, at, withAt)
	if err != nil {
		a.failComparison(w, err)
		return
	}
	res, err := comparar.Walk(r.Context(), a.t.JD, pair)
	if err != nil {
		a.failComparison(w, err)
		return
	}
	out, err := cargar.Projects(r.Context(), a.t.JD, pair, res)
	if err != nil {
		a.failComparison(w, err)
		return
	}
	okDiff(w, out)
}

func (a *API) propReviewSummary(w http.ResponseWriter, r *http.Request, c caller) {
	_, pr, good := a.propFor(w, r, c)
	if !good {
		return
	}
	if c.actor.IsAnonymous() {
		w.Header().Set("WWW-Authenticate", `Bearer realm="jighub"`)
		fail(w, http.StatusUnauthorized, "unauthorized", "El resumen de una propuesta necesita un token.")
		return
	}
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if since := r.URL.Query().Get("since"); since != "" {
		a.propReviewSummarySince(w, r, c, p, pr, since)
		return
	}
	// Lo guardado, el mismo tope que verla, y lo que se lee de la base para comparar.
	ctx, release, err := a.prop.Props.ReserveSides(r.Context(), pr, listMemory)
	if err != nil {
		a.failProp(w, err)
		return
	}
	r = hold(w, r, ctx, 0, release)
	out, err := cargar.Proposal(r.Context(), a.reads(p), a.prop.Props, p, pr)
	if err != nil {
		a.failProp(w, err)
		return
	}
	okDiff(w, out)
}

// propReviewSummarySince resume de la versión since a la actual.
func (a *API) propReviewSummarySince(w http.ResponseWriter, r *http.Request, c caller, p store.Project, pr proposals.Proposal, since string) {
	from, good := a.sinceVersion(w, r, c, p, pr, since, "el resumen")
	if !good {
		return
	}
	// Las dos versiones guardadas, como para compararlas, y lo que se lee de la base.
	ctx, release, err := a.prop.Props.ReserveCompareSides(r.Context(), pr, from, listMemory)
	if err != nil {
		a.failProp(w, err)
		return
	}
	r = hold(w, r, ctx, 0, release)
	out, why, err := cargar.Since(r.Context(), a.reads(p), a.prop.Props, p, pr, from)
	switch {
	case err != nil:
		a.failProp(w, err)
	case why != "":
		fail(w, http.StatusGone, "gone", why)
	default:
		okDiff(w, out)
	}
}

// SetFixedReads pone las lecturas de jig que recuerdan lo de un @N. Sin ellas se pide siempre.
func (a *API) SetFixedReads(f func(store.Project) cargar.CrossJD) { a.fixed = f }

// reads es por donde se lee lo de p para un resumen.
func (a *API) reads(p store.Project) cargar.CrossJD {
	if a.fixed != nil {
		return a.fixed(p)
	}
	return a.t.JD
}
