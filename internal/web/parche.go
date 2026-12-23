package web

// Descargar un cambio o una comparación como parche: su dirección acabada en .diff (solo el diff) o en .patch (además, la
// cabecera para `git am`). Los ve quien ve el diff.

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/udiff"
)

// cutPatch separa «.patch» o «.diff» del final de una dirección.
func cutPatch(s string) (rest, ext string, ok bool) {
	for _, ext := range []string{"patch", "diff"} {
		if rest, ok := strings.CutSuffix(s, "."+ext); ok {
			return rest, ext, true
		}
	}
	return s, "", false
}

// writePatch responde con el parche de spec (un @N o un jigd.RangeSpec); rel lo deja en un archivo o una carpeta.
func (s *Server) writePatch(ctx context.Context, w http.ResponseWriter, r *http.Request, p store.Project, spec any, rel, mail, name string) {
	d, err := s.jd.DiffAll(ctx, p.JigdProject, spec)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	body := append([]byte(mail), udiff.GitPatch(udiff.Under(d.Files, rel))...)
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

func (s *Server) changePatch(w http.ResponseWriter, r *http.Request, ref ProjectRef, ext string) {
	tx, ok := parseTx(r)
	if !ok {
		s.notFound(w, r)
		return
	}
	ctx, release, err := tope.Heavy.Reserve(r.Context(), compareMemory) // el diff entero, como una comparación
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	defer release()
	mail := ""
	if ext == "patch" {
		pr := proposals.Proposal{Title: "@" + strconv.FormatUint(tx, 10)}
		if ref.Trunk == "" { // el índice de cambios es el de principal
			rec, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: ref.Project.ID, Tx: int64(tx)})
			if err == nil {
				pr.Title, pr.CreatedAt, pr.Author.Handle = rec.Motive, rec.LandedAt.Time, rec.Agent
				if rec.Human != nil && *rec.Human != "" {
					pr.Author.Handle = *rec.Human
				}
			}
		}
		mail = proposals.PatchMail(pr)
	}
	rel, err := cleanPath(r.URL.Query().Get("ruta"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	s.writePatch(ctx, w, r, ref.Project, tx, rel, mail, ref.Project.Slug+"-"+strconv.FormatUint(tx, 10)+"."+ext)
}

// comparePatch es el parche de un rango: `rango.patch` o `rango.diff`, con `ruta` para un solo archivo o carpeta.
func (s *Server) comparePatch(w http.ResponseWriter, r *http.Request, ref ProjectRef, spec, ext string) {
	if from, to, ok := parseCrossRange(spec); ok { // comparar_troncos.go
		s.comparePatchCross(w, r, ref, from, to, ext)
		return
	}
	trunk, a, b, ok := parseRangeT(spec)
	if !ok || a > b {
		s.notFound(w, r)
		return
	}
	ctx, ref, ok := s.scopeTrunk(w, r, ref, trunk)
	if !ok {
		return
	}
	rel, err := cleanPath(r.URL.Query().Get("ruta"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	name := ref.Project.Slug + "-" + strconv.FormatUint(a, 10) + "-" + strconv.FormatUint(b, 10)
	mail := ""
	if ext == "patch" {
		mail = proposals.PatchMail(proposals.Proposal{Title: "Cambios de @" + strconv.FormatUint(a, 10) + " a @" + strconv.FormatUint(b, 10)})
	}
	s.writePatch(ctx, w, r, ref.Project, jigd.RangeSpec(a, b), rel, mail, name+"."+ext)
}

// patchHref es la descarga de lo que compara la página.
func patchHref(vm CompareVM, ext string) string {
	href := vm.Base + "/comparar/" + rangeSeg(vm.Proj.Trunk, vm.A, vm.B) + "." + ext
	if vm.Path != "" {
		href += "?ruta=" + escQuery(vm.Path)
	}
	return href
}
