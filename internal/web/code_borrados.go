package web

// `/{org}/{proj}/borrados[/{ruta}]`: los archivos que ya no están, qué cambio los borró, por qué y cómo recuperarlos
// (internal/autoria, docs/diseno/HISTORIA-Y-ARBOL.md). Solo principal.

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/claves"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

const (
	deletedPageSize = 60
	// deletedMovedBudget es lo que la página gasta en preguntar a jig si lo borrado se movió.
	deletedMovedBudget = 2 * time.Second
)

// DeletedVM es la página de archivos borrados de una carpeta.
type DeletedVM struct {
	// Find es lo que se busca en las rutas (?q=).
	Find string
	Page
	L     codeLinks
	Path  string
	Rows  []autoria.DeletedFile
	Older string // dirección de la página siguiente
	// CanRestore: quien mira puede dejar el archivo como estaba (code_restaurar.go).
	CanRestore bool
	Pending    bool
}

func deletedHref(base, rel string) string {
	if rel == "" {
		return base + "/borrados"
	}
	return base + "/borrados/" + escPath(rel)
}

func (s *Server) codeDeleted(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	rel, err := cleanPath(r.PathValue("path"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	skip := 0
	if v := r.URL.Query().Get("desde"); v != "" {
		if skip, err = strconv.Atoi(v); err != nil || skip < 0 || skip > autoria.MaxDeletedSkip {
			s.fail(w, r, http.StatusBadRequest, "Esa página no existe", "Vuelve a la primera página de la lista.")
			return
		}
	}
	find := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(find) > autoria.MaxDeletedFind || !utf8.ValidString(find) || strings.ContainsRune(find, 0) {
		s.fail(w, r, http.StatusBadRequest, "Esa búsqueda no vale", "Escribe un trozo más corto de la ruta.")
		return
	}
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "codigo", "Archivos borrados")
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	upTo := pg.Status.Tip
	p := ref.Project
	vm := DeletedVM{Page: pg, L: codeLinks{Base: ref.Base(), Tx: upTo, AtTip: true}, Path: rel, Find: find}
	vm.Title = "Archivos borrados · " + p.Name
	if rel != "" {
		vm.Title = "Borrados de " + rel + " · " + p.Name
		vm.Crumbs = append(vm.Crumbs, s.pathCrumbs(vm.L, rel, true)...)
	}
	vm.Crumbs = append(vm.Crumbs, Crumb{Label: "borrados"})
	if !s.ensurePaths(ctx, p, upTo) {
		vm.Pending = true
		s.render(w, r, http.StatusOK, deletedPageView(vm))
		return
	}
	files, more, err := autoria.DeletedFiles(ctx, s.pool, p.ID, rel, vm.Find, int64(upTo), skip, deletedPageSize)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los borrados", "Vuelve a intentarlo en unos segundos.")
		return
	}
	cctx, cancel := context.WithTimeout(ctx, deletedMovedBudget)
	defer cancel()
	autoria.MarkMoved(cctx, files, func(ctx context.Context, tx uint64) (jigd.Diff, error) {
		return s.jd.DiffStat(ctx, p.JigdProject, tx)
	})
	s.titleMotives(ctx, p.ID, motiveFields(files, func(f *autoria.DeletedFile) *string { return &f.Motive })...)
	for i := range files {
		files[i].Motive = claves.Redact(files[i].Motive)
	}
	vm.Rows = files
	if more && skip+len(files) <= autoria.MaxDeletedSkip {
		vm.Older = deletedHref(ref.Base(), rel) + "?desde=" + strconv.Itoa(skip+len(files))
		if vm.Find != "" {
			vm.Older += "&q=" + escQuery(vm.Find)
		}
	}
	vm.CanRestore = u != nil && !p.ArchivedAt.Valid && !codeClosed(ctx) && s.can(ctx, u, authz.ProjectPropose, ref)
	s.render(w, r, http.StatusOK, deletedPageView(vm))
}
