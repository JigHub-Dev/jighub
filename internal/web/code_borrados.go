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
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

const (
	deletedPageSize = 60
	// deletedMovedBudget es lo que la página gasta en preguntar a jig si lo borrado se movió.
	deletedMovedBudget = 2 * time.Second
)

func (s *Server) codeDeleted(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	rel, err := cleanPath(r.PathValue("path"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	skip := 0
	if v := r.URL.Query().Get("desde"); v != "" {
		if skip, err = strconv.Atoi(v); err != nil || skip < 0 || skip > autoria.MaxDeletedSkip {
			s.fail(w, r, http.StatusBadRequest, textos.OrgBPaginaNoExiste.T(r.Context()), textos.OrgBVuelvePrimera.T(r.Context()))
			return
		}
	}
	find := strings.TrimSpace(r.URL.Query().Get("q"))
	if len(find) > autoria.MaxDeletedFind || !utf8.ValidString(find) || strings.ContainsRune(find, 0) {
		s.fail(w, r, http.StatusBadRequest, textos.OrgBBusquedaNoVale.T(r.Context()), textos.OrgBTrozoCorto.T(r.Context()))
		return
	}
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "codigo", textos.OrgBArchivosBorrados.T(ctx))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	upTo := pg.Status.Tip
	p := ref.Project
	vm := vcodigo.DeletedVM{Page: pg, L: vbase.CodeLinks{Base: ref.Base(), Tx: upTo, AtTip: true}, Path: rel, Find: find}
	vm.Title = textos.OrgBArchivosBorrados.T(ctx) + " · " + p.Name
	if rel != "" {
		vm.Title = textos.OrgBBorradosDe.T(ctx, rel) + " · " + p.Name
		vm.Crumbs = append(vm.Crumbs, s.pathCrumbs(vm.L, rel, true)...)
	}
	vm.Crumbs = append(vm.Crumbs, vbase.Crumb{Label: textos.OrgBMigaBorrados.T(ctx)})
	if !s.ensurePaths(ctx, p, upTo) {
		vm.Pending = true
		s.render(w, r, http.StatusOK, vcodigo.DeletedPageView(vm))
		return
	}
	files, more, err := autoria.DeletedFiles(ctx, s.pool, p.ID, rel, vm.Find, int64(upTo), skip, deletedPageSize)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.OrgBNoLeerBorrados.T(r.Context()), textos.OrgBIntentaSegundos.T(r.Context()))
		return
	}
	cctx, cancel := context.WithTimeout(ctx, deletedMovedBudget)
	defer cancel()
	autoria.MarkMoved(cctx, files, func(ctx context.Context, tx uint64) (jigd.Diff, error) {
		return s.jd.DiffStat(ctx, p.JigdProject, tx)
	})
	s.titleMotives(ctx, p.ID, motiveFields(files, func(f *autoria.DeletedFile) *string { return &f.Motive })...)
	autoria.Firmar(ctx, s.q, p.ID, files, func(f *autoria.DeletedFile) uint64 { return f.Tx },
		func(f *autoria.DeletedFile, x autoria.Firma) { f.Agent = x.Autor })
	for i := range files {
		files[i].Motive = claves.Redact(files[i].Motive)
	}
	vm.Rows = files
	if more && skip+len(files) <= autoria.MaxDeletedSkip {
		vm.Older = vcodigo.DeletedHref(ref.Base(), rel) + "?desde=" + strconv.Itoa(skip+len(files))
		if vm.Find != "" {
			vm.Older += "&q=" + vcodigo.EscQuery(vm.Find)
		}
	}
	vm.CanRestore = u != nil && !p.ArchivedAt.Valid && !vbase.CodeClosed(ctx) && !vbase.ReceiveOnly(ctx) && s.can(ctx, u, authz.ProjectPropose, ref)
	s.render(w, r, http.StatusOK, vcodigo.DeletedPageView(vm))
}
