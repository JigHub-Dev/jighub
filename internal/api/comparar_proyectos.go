package api

// Comparar dos proyectos, o un derivado con su original (docs/diseno/COMPARAR-PROYECTOS.md). El MCP y «jh» van sobre esta ruta.
// El permiso de los dos lados se decide antes de pedir nada a jig; a quien no puede leer uno se le contesta como si no existiera.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/comparar"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tope"
)

const comparisonRoute = "GET /api/v1/projects/{org}/{project}/comparison"

func init() {
	docs[comparisonRoute] = opDoc{Tag: tProys, Summary: "Comparar con otro proyecto", Perm: authz.ProjectRead, Resp: comparisonJSON{},
		Desc: "Qué archivos tiene este proyecto distintos de los de `with` (otro proyecto, de cualquier organización): `add` está aquí y no allí, `delete` allí y no aquí, `modify` en los dos. Hay que poder leer los dos; si no, se contesta como si no existiera. De cada uno se compara principal, o el tronco de versión de `trunk` y `with_trunk`; `with` puede ser este mismo proyecto. Lo recortado por tamaño se dice en `truncated` y en la nota de cada archivo, y lo que parece una clave va tapado.",
		Query: []Param{
			{Name: "with", In: "query", Type: "string", Desc: "El otro proyecto, `organización/proyecto`. Sin él, el original si este es un derivado."},
			{Name: "trunk", In: "query", Type: "string", Desc: "El tronco de este proyecto; sin él, principal."},
			{Name: "with_trunk", In: "query", Type: "string", Desc: "El tronco de `with`; sin él, principal."},
			{Name: "at", In: "query", Type: "integer", Desc: "El `@N` de este proyecto; sin él, su punta."},
			{Name: "with_at", In: "query", Type: "integer", Desc: "El `@N` de `with`; sin él, su punta."},
			{Name: "path", In: "query", Type: "string", Desc: "Solo ese archivo, con su diff."},
			{Name: "stat", In: "query", Type: "boolean", Desc: "`true`: la lista sin el texto de los diffs."},
			pIgnoreSpace, pContext, // diff_espacios.go
			{Name: "cells", In: "query", Type: "boolean", Desc: "`true` con `path` de un `.csv`, `.tsv`, `.ipynb`, `.md`, `.geojson`, `.topojson` o `.stl`: la comparación por filas y celdas (o bloques) (`from` es el `@N` de `with` y `to` el de este proyecto); con `format=text`, escrita."},
		}}
}

type comparisonFileJSON struct {
	Path string `json:"path"`
	Op   string `json:"op"` // add | delete | modify | rename
	// OldPath, en `rename`, es la ruta en `with`.
	OldPath string `json:"old_path,omitempty"`
	// Size es lo que pesa aquí y WithSize en `with`.
	Size     int64  `json:"size,omitempty"`
	WithSize int64  `json:"with_size,omitempty"`
	Diff     string `json:"diff,omitempty"`
	Added    int    `json:"added,omitempty"`   // líneas
	Removed  int    `json:"removed,omitempty"` // líneas
	Binary   bool   `json:"binary,omitempty"`
	Note     string `json:"note,omitempty"`
	// Con `ignore_space`: las líneas que solo cambiaban espacios, y si no quedaba nada más.
	HiddenLines int  `json:"hidden_lines,omitempty"`
	SpaceOnly   bool `json:"space_only,omitempty"`
}

type proposeHintJSON struct {
	Project string `json:"project"` // donde se abre la propuesta
	Source  string `json:"source"`  // `source.project` al proponer
	URL     string `json:"url"`
}

type comparisonJSON struct {
	Project string `json:"project"`
	At      uint64 `json:"at"`
	With    string `json:"with"`
	WithAt  uint64 `json:"with_at"`
	// Trunk y WithTrunk van solo cuando ese lado no es principal.
	Trunk     string `json:"trunk,omitempty"`
	WithTrunk string `json:"with_trunk,omitempty"`
	// Added, Removed y Changed son archivos; no van al pedir un solo `path`.
	Added   *int `json:"added,omitempty"`
	Removed *int `json:"removed,omitempty"`
	Changed *int `json:"changed,omitempty"`
	Renamed *int `json:"renamed,omitempty"` // movidos sin cambios
	// RenamedEdited son los movidos que además cambiaron: `rename` con diff (o sin él con `stat`).
	RenamedEdited *int `json:"renamed_edited,omitempty"`
	// Truncated dice qué se recortó; vacío, la lista y las cifras están enteras.
	Truncated []string             `json:"truncated"`
	Files     []comparisonFileJSON `json:"files"`
	// Propose va cuando este proyecto es un derivado de `with` y puedes proponerle lo tuyo.
	Propose *proposeHintJSON `json:"propose,omitempty"`
}

// compareMay decide con la cuenta y el token de c, en la organización de cada proyecto.
func (a *API) compareMay(c caller) comparar.May {
	return func(ctx context.Context, t comparar.Target) bool { return a.can(ctx, c, authz.ProjectRead, t.Project) }
}

func (a *API) failComparison(w http.ResponseWriter, err error) {
	var said *comparar.Error
	var mem *tope.MemoryError
	switch {
	case errors.Is(err, comparar.ErrNoProject), errors.Is(err, comparar.ErrNoFile):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, comparar.ErrNoWith):
		fail(w, http.StatusBadRequest, "invalid_request", "Pasa with=organización/proyecto: no hay un original a la vista con el que comparar.")
	case errors.As(err, &said):
		fail(w, http.StatusUnprocessableEntity, "invalid", said.Msg)
	case errors.As(err, &mem):
		failMemory(w, err)
	default:
		a.failJD(w, err)
	}
}

func (a *API) comparison(w http.ResponseWriter, r *http.Request, c caller) {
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
	file := ""
	if raw := q.Get("path"); raw != "" {
		clean, okp := cleanPath(raw)
		if !okp || clean == "" {
			fail(w, http.StatusBadRequest, "invalid_request", msgBadPath)
			return
		}
		file = clean
	}
	cells := wantsCells(r)
	if cells {
		if file, good = cellsPath(w, r); !good {
			return
		}
	}
	// Los dos permisos, antes de leer nada de jig.
	here := comparar.Target{Org: org, Project: p}
	with, err := a.comparisonWith(r.Context(), q, p, c)
	if err != nil {
		a.failComparison(w, err)
		return
	}
	trim, good := trimOf(w, r)
	if !good {
		return
	}
	stat := q.Get("stat") == "true"
	weight := int64(diffMemory)
	switch {
	case cells:
		weight = cellsMemory
	case stat:
		weight = listMemory
	}
	if r, good = a.heavy(w, r, weight); !good {
		return
	}
	ctx := r.Context()
	pair, err := a.comparisonPair(ctx, q, here, with, at, withAt)
	if err != nil {
		a.failComparison(w, err)
		return
	}
	if cells {
		res, err := comparar.Cells(ctx, a.t.JD, pair, file)
		if err != nil {
			a.failComparison(w, err)
			return
		}
		sendCells(w, r, cellsJSON{From: pair.Base.Tx, To: pair.Head.Tx, Path: file, Result: res})
		return
	}
	out := comparisonJSON{Project: here.Path(), At: pair.Head.Tx, With: with.Path(), WithAt: pair.Base.Tx,
		Trunk: pair.Head.Trunk, WithTrunk: pair.Base.Trunk, Truncated: []string{}, Files: []comparisonFileJSON{}, Propose: a.proposeHint(r, c, pair)}
	if file != "" {
		d, _, err := comparar.DiffFile(ctx, a.t.JD, pair, file)
		if err != nil {
			a.failComparison(w, err)
			return
		}
		if d.Op != "" {
			one := comparisonFileJSON{Path: d.Path, Op: d.Op, Added: d.Added, Removed: d.Removed, Binary: d.Binary, Note: d.Note}
			one.Diff, one.HiddenLines, one.SpaceOnly = trim.file(d.Diff)
			out.Files = append(out.Files, one)
		}
		okDiff(w, out)
		return
	}
	res, err := comparar.Walk(ctx, a.t.JD, pair)
	if err != nil {
		a.failComparison(w, err)
		return
	}
	out.Added, out.Removed, out.Changed, out.Renamed, out.RenamedEdited = &res.Added, &res.Removed, &res.Modified, &res.Renamed, &res.Edited
	out.Truncated = append(out.Truncated, res.Truncated...)
	var diffs []comparar.FileDiff
	if !stat {
		if diffs, err = comparar.Diffs(ctx, a.t.JD, pair, res.Files); err != nil {
			a.failComparison(w, err)
			return
		}
	}
	for i, f := range res.Files {
		j := comparisonFileJSON{Path: f.Path, Op: f.Op, OldPath: f.OldPath, Size: f.HeadSize, WithSize: f.BaseSize}
		if f.ModeOnly {
			j.Note = comparar.NoteMode
		}
		if diffs != nil {
			d := diffs[i]
			j.Added, j.Removed, j.Binary, j.Note = d.Added, d.Removed, d.Binary, d.Note
			j.Diff, j.HiddenLines, j.SpaceOnly = trim.file(d.Diff)
		}
		out.Files = append(out.Files, j)
	}
	okDiff(w, out)
}

// comparisonAt son los @N de `at` y `with_at` (0: la punta); con falso ya contestó.
func comparisonAt(w http.ResponseWriter, q url.Values) (at, withAt uint64, ok bool) {
	num := func(k string) (uint64, bool) {
		v := strings.TrimPrefix(q.Get(k), "@")
		if v == "" {
			return 0, true
		}
		n, err := strconv.ParseUint(v, 10, 63)
		if err != nil || n == 0 {
			fail(w, http.StatusBadRequest, "invalid_request", k+" es un @N.")
			return 0, false
		}
		return n, true
	}
	if at, ok = num("at"); !ok {
		return 0, 0, false
	}
	withAt, ok = num("with_at")
	return at, withAt, ok
}

// comparisonWith abre el proyecto de `with`, o el original si p es un derivado, solo si c lo puede leer.
func (a *API) comparisonWith(ctx context.Context, q url.Values, p store.Project, c caller) (comparar.Target, error) {
	may := a.compareMay(c)
	if name := strings.TrimSpace(q.Get("with")); name != "" {
		return comparar.Open(ctx, a.d.Q, name, may)
	}
	return comparar.Origin(ctx, a.d.Q, p, may)
}

// comparisonPair fija los dos lados. Los permisos ya se miraron.
func (a *API) comparisonPair(ctx context.Context, q url.Values, here, with comparar.Target, at, withAt uint64) (pair comparar.Pair, err error) {
	if pair.Head, err = comparar.PinTrunk(ctx, a.t.JD, here, q.Get("trunk"), at); err == nil {
		pair.Base, err = comparar.PinTrunk(ctx, a.t.JD, with, q.Get("with_trunk"), withAt)
	}
	return pair, err
}

// proposeHint es el enlace para proponer, si Head es un derivado de Base y quien mira puede proponer desde él.
func (a *API) proposeHint(r *http.Request, c caller, pair comparar.Pair) *proposeHintJSON {
	base, head := pair.Base, pair.Head
	if c.actor.IsAnonymous() || !pair.Derived() || !pair.OnPrincipal() || base.Project.ArchivedAt.Valid {
		return nil
	}
	may := func(act authz.Action, p store.Project) bool {
		return a.can(rls.WithOrg(r.Context(), p.OrgID), c, act, p)
	}
	if !may(authz.ProjectPropose, base.Project) || !may(authz.ProjectLand, head.Project) {
		return nil
	}
	if a.prop.Props != nil && a.prop.Props.TakesNew(r.Context(), base.Project) != nil { // solo recibe: no hay a dónde proponer
		return nil
	}
	return &proposeHintJSON{Project: base.Path(), Source: head.Path(),
		URL: strings.TrimRight(a.d.BaseURL, "/") + "/" + base.Path() + "/propuestas/nueva?derivado=" + head.Path()}
}
