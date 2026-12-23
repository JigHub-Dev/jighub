package api

// El parche de un cambio o de un rango, como texto: lo que se aplica con `git apply` o `git am`.
//
//	GET …/changes/{tx}/patch?format=&path=&reverse=&line=&side=
//	GET …/compare/patch?from=&to=&format=&path=&reverse=&line=&side=

import (
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/trunks"
	"jighub/internal/udiff"
)

func init() {
	format := Param{Name: "format", In: "query", Type: "string", Enum: []string{"diff", "patch"}, Desc: "`diff` (por defecto) es solo el diff; `patch` añade la cabecera para `git am`."}
	only := Param{Name: "path", In: "query", Type: "string", Desc: "Solo lo de ese archivo o carpeta."}
	reverse := Param{Name: "reverse", In: "query", Type: "boolean", Desc: "Al revés: aplicar el parche deshace el cambio (se aplica con `patch` en `POST …/commits`)."}
	line := Param{Name: "line", In: "query", Type: "integer", Desc: "Con `path` de un archivo, solo el tramo que contiene esa línea."}
	side := Param{Name: "side", In: "query", Type: "string", Enum: []string{"new", "old"}, Desc: "De qué lado es `line`: `new` (por defecto) o `old`."}
	desc := "Un archivo sin texto (binario o demasiado grande) queda nombrado y aplicar el parche no lo trae. Con `reverse` o `line`, uno así es 422."
	docs["GET "+projectGroup+"/changes/{tx}/patch"] = opDoc{Tag: tTronco, Summary: "Parche de un cambio", Public: true, Perm: authz.ProjectRead, Download: "text/plain", Query: []Param{format, only, reverse, line, side, pReadTrunk}, Desc: desc}
	docs["GET "+projectGroup+"/compare/patch"] = opDoc{Tag: tTronco, Summary: "Parche de un rango", Public: true, Perm: authz.ProjectRead, Download: "text/plain",
		Query: []Param{{Name: "from", In: "query", Type: "integer", Required: true, Desc: "El @N de partida (no incluido)."}, {Name: "to", In: "query", Type: "integer", Required: true, Desc: "El @N de llegada."}, format, only, reverse, line, side, pReadTrunk,
			{Name: "from_trunk", In: "query", Type: "string", Desc: "Tronco de `from`, si no es el de `to`."}, {Name: "to_trunk", In: "query", Type: "string", Desc: "Tronco de `to`."}}, Desc: desc}
}

func (a *API) writePatch(w http.ResponseWriter, r *http.Request, p store.Project, spec any, mail string) {
	q := r.URL.Query()
	rel, valid := cleanPath(q.Get("path"))
	if !valid {
		fail(w, http.StatusBadRequest, "invalid_request", msgBadPath)
		return
	}
	line := 0
	if v := q.Get("line"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 || rel == "" {
			fail(w, http.StatusBadRequest, "invalid_request", "line es un número de línea y va con path.")
			return
		}
		line = n
	}
	reverse := q.Get("reverse") == "true" || q.Get("reverse") == "1"
	r, good := a.heavy(w, r, diffMemory)
	if !good {
		return
	}
	d, err := a.t.JD.DiffAll(r.Context(), p.JigdProject, spec)
	if err != nil {
		a.failJD(w, err)
		return
	}
	files, err := udiff.Select(d.Files, rel, line, q.Get("side") == "old", reverse)
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, "no_patch", err.Error())
		return
	}
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(append([]byte(mail), udiff.GitPatch(files)...))
}

func (a *API) changePatch(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	r = readTrunk(r)
	tx, good := txParam(w, r)
	if !good {
		return
	}
	mail := ""
	if r.URL.Query().Get("format") == "patch" {
		pr := proposals.Proposal{Title: "@" + strconv.FormatUint(tx, 10)}
		if jigd.TrunkOf(r.Context()) == "" {
			if rec, err := a.d.Q.GetTrunkRecord(r.Context(), store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(tx)}); err == nil {
				pr.Title, pr.CreatedAt, pr.Author.Handle = mensaje.Titulo(rec.Motive), rec.LandedAt.Time, rec.Agent
				if rec.Human != nil && *rec.Human != "" {
					pr.Author.Handle = *rec.Human
				}
			}
		}
		mail = proposals.PatchMail(pr)
	}
	a.writePatch(w, r, p, tx, mail)
}

func (a *API) comparePatch(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	r = readTrunk(r)
	num := func(k string) (uint64, bool) {
		n, err := strconv.ParseUint(strings.TrimPrefix(r.URL.Query().Get(k), "@"), 10, 64)
		return n, err == nil && n > 0
	}
	fromTrunk, toTrunk := compareSides(r) // comparar_troncos.go
	if from, ok1 := num("from"); fromTrunk != toTrunk && ok1 {
		if to, ok2 := num("to"); ok2 {
			if !crossNames(w, fromTrunk, toTrunk) {
				return
			}
			mail := ""
			if r.URL.Query().Get("format") == "patch" {
				mail = proposals.PatchMail(proposals.Proposal{Title: "Cambios de " + trunks.Point{Trunk: fromTrunk, Tx: from}.Ref() + " a " + trunks.Point{Trunk: toTrunk, Tx: to}.Ref()})
			}
			a.writePatch(w, r.WithContext(jigd.WithTrunk(r.Context(), "")), p, crossSpec(fromTrunk, from, toTrunk, to), mail)
			return
		}
	}
	r = r.WithContext(jigd.WithTrunk(r.Context(), fromTrunk))
	r, good = a.markerRefs(w, r, p, "from", "to") // marcadores_ref.go
	if !good {
		return
	}
	from, ok1 := num("from")
	to, ok2 := num("to")
	if fromTrunk != toTrunk || !ok1 || !ok2 || from >= to {
		fail(w, http.StatusBadRequest, "invalid_request", "Pasa from y to como números de cambio, con from menor que to.")
		return
	}
	mail := ""
	if r.URL.Query().Get("format") == "patch" {
		mail = proposals.PatchMail(proposals.Proposal{Title: "Cambios de @" + strconv.FormatUint(from, 10) + " a @" + strconv.FormatUint(to, 10)})
	}
	a.writePatch(w, r, p, jigd.RangeSpec(from, to), mail)
}
