package web

// «Cambió desde tu revisión»: el aviso al entrar en una propuesta, la marca en la lista y la pestaña Archivos con solo lo que
// cambió entre aquella versión y la actual (?desde=K). La comparación la arma proposals.Compare y la pinta la misma isla del diff.
// Todo pide sesión: un visitante no ve nada de esto.

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

// PropDesde es el aviso: la propuesta cambió desde la versión K.
type PropDesde struct {
	K     int
	Sight bool // K sale del diff que se le pintó en este navegador, no de un comentario suyo
	Gone  bool // la copia de la versión K ya no está: no hay comparación
}

// PropCompara es la pestaña Archivos con solo lo que cambió desde la versión From.
type PropCompara struct {
	From             int
	Why              string // por qué no se puede comparar
	Same             bool   // las dos versiones dejan los archivos igual
	BaseFrom, BaseTo uint64 // distintos: la comparación puede traer cambios del tronco
}

// propDesdeVM llena el aviso y, con ?desde= en Archivos, la comparación. Si algo no se puede leer, la página sale sin ellos.
func (s *Server) propDesdeVM(r *http.Request, ref ProjectRef, u *store.User, vm *PropVM) {
	if u == nil || vm.P.Rev < 2 {
		return
	}
	ctx := r.Context()
	var k int
	var sight bool
	seen, err := s.props.LastReviewed(ctx, ref.Project, *u, vm.P.Number)
	if err != nil {
		s.logErr(r, err)
	} else {
		k, sight = seen[vm.P.Number].Since(vm.Seen)
	}
	from := 0
	if vm.Tab == "archivos" {
		from, _ = strconv.Atoi(r.URL.Query().Get("desde"))
	}
	if from >= vm.P.Rev {
		from = 0
	}
	if k == 0 && from < 1 {
		return
	}
	revs, err := s.props.Revisions(ctx, vm.P)
	if err != nil {
		s.logErr(r, err)
		return
	}
	rev := func(n int) (proposals.Revision, bool) {
		i := slices.IndexFunc(revs, func(v proposals.Revision) bool { return v.Rev == n })
		if i < 0 {
			return proposals.Revision{}, false
		}
		return revs[i], true
	}
	if old, ok := rev(k); ok {
		vm.Desde = &PropDesde{K: k, Sight: sight, Gone: old.Files == 0}
	}
	old, okOld := rev(from)
	cur, okCur := rev(vm.P.Rev)
	if !okOld || !okCur {
		return
	}
	vm.Compara = &PropCompara{From: from, BaseFrom: old.BaseTx, BaseTo: cur.BaseTx}
	switch {
	case old.Files == 0: // liberar.go vacía las versiones anteriores
		vm.Compara.Why = "La copia de la versión " + strconv.Itoa(from) + " se borró para liberar espacio: no se puede comparar con la actual."
	case vm.purged():
		vm.Compara.Why = "La copia de los archivos se borró para liberar espacio: no se puede comparar."
	case old.BaseTx == cur.BaseTx:
		vm.Compara.Same = s.props.SameFiles(ctx, vm.P, from, vm.P.Rev)
	}
}

// propCompareJSON es diff.json?desde=K: el mismo contrato de la isla, con lo que cambió entre la versión K y la actual. Sin
// comentarios ni «visto»: una comparación no es haber visto la versión.
func (s *Server) propCompareJSON(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, pr proposals.Proposal) {
	if u == nil {
		s.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Entra para comparar versiones."})
		return
	}
	from, err := strconv.Atoi(r.URL.Query().Get("desde"))
	if err != nil || from < 1 || from >= pr.Rev {
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": "Esa versión no es anterior a la actual."})
		return
	}
	if r.URL.Query().Get("celdas") != "" { // por celdas (comparar_celdas.go)
		s.propCompareCellsJSON(w, r, ref, pr, from)
		return
	}
	ctx, release, err := s.props.ReserveCompare(r.Context(), pr, from)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	path := r.URL.Query().Get("archivo") // la isla solo lo pide para el color
	cmp, err := s.props.Compare(ctx, ref.Project, pr, from, path)
	switch {
	case proposals.IsUserError(err):
		s.writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	case err != nil:
		s.writeJSON(w, http.StatusInternalServerError, map[string]string{"error": ownFault(ctx, "No pudimos comparar las versiones.", err)})
		return
	case cmp.Why != "":
		s.writeJSON(w, http.StatusConflict, map[string]string{"error": cmp.Why})
		return
	}
	if wantsColour(r) {
		var hl []string
		if len(cmp.Files) == 1 {
			c := cmp.Files[0]
			hl = s.diffColour(ctx, path, c.OldPath, c.Diff)
		}
		s.writeBuiltJSON(ctx, w, map[string][]string{"hl": hl})
		return
	}
	type label struct {
		Kind   string `json:"kind"`
		Motive string `json:"motive"`
		Rango  string `json:"rango"`
	}
	out := struct {
		Files   []islandFile `json:"files"`
		Added   int          `json:"added"`
		Removed int          `json:"removed"`
		Label   label        `json:"label"`
		Version int          `json:"version"`
	}{Files: []islandFile{}, Version: pr.Rev, Label: label{Kind: "proposal", Motive: pr.Title, Rango: "propuesta #" + strconv.Itoa(pr.Number) + " · versión " + strconv.Itoa(from) + " a " + strconv.Itoa(pr.Rev)}}
	for _, c := range cmp.Files {
		f := propIslandFile(c.Change)
		if c.Missing == "" {
			f.Cells = cellsKind(c.Path) // se pide con ?desde= y celdas=1
		}
		if c.Note == proposals.NotComparedNote {
			f.Truncated, f.Note = true, c.Note
		} else {
			f.Aviso = c.Note
		}
		if c.Mixed {
			f.Aviso = strings.TrimSpace(f.Aviso + " " + proposals.MixedNote)
		}
		out.Added += c.Added
		out.Removed += c.Removed
		out.Files = append(out.Files, f)
	}
	s.writeBuiltJSON(ctx, w, out)
}
