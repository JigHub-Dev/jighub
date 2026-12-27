package web

import (
	"context"
	"html"
	"net/http"
	"regexp"
	"strings"

	"github.com/a-h/templ"

	"jighub/internal/authz"
	"jighub/internal/db"
	"jighub/internal/store"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Inicio (`/{org}/{proj}/`) es la portada del proyecto y está hecha para leer: el README como protagonista y «Acerca de» al lado.
// Los archivos viven en Código (`/arbol/`).

func (s *Server) homePage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	panelOnly := wantsPanel(w, r)
	pg, rf, entries, name, err := s.frontOf(ctx, ref, u)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if panelOnly {
		if name == "" {
			s.notFound(w, r)
			return
		}
		row, _, err := s.docsRow(ctx, ref, u, rf.Tx, entries, name, ref.Base()+"/")
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		edit := s.editAccess(ctx, ref, u, rf, name, vbase.KindMarkdown, false).EditHref
		s.render(w, r, http.StatusOK, vbase.DocsPanel(s.readmePanel(ctx, ref, rf, name, row, edit)))
		return
	}
	// A la portada llega quien no puede entrar en otra página (deny): sin esto el aviso salía en la siguiente que abriera.
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	// Sin README en la raíz no hay Inicio: la portada es el código (sin Inicio en las pestañas, navegacion.go), y un proyecto
	// sin ningún archivo enseña los primeros pasos.
	switch {
	case len(entries) == 0:
		s.firstSteps(w, r, ref, u)
		return
	case name == "":
		s.codeList(w, r, ref, u, "", true)
		return
	}
	// Aquí se llega también tras s.finish (aceptar una invitación): su aviso se lee aquí y no en la página siguiente.
	if kind, text := s.avisoTake(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	// La fila de documentos y el estado del índice, que renderHome necesita, van juntos.
	var row *vbase.DocsRow
	var newHref string
	var index indexSeen
	err = db.Juntas(ctx, func(ctx context.Context) (err error) {
		row, newHref, err = s.docsRow(ctx, ref, u, rf.Tx, entries, name, ref.Base()+"/")
		return
	}, func(ctx context.Context) error {
		index.state, index.err = s.q.GetIndexState(ctx, ref.Project.ID)
		return nil
	})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	r = r.WithContext(context.WithValue(ctx, indexKey{ref.Project.ID}, index))
	s.renderHome(w, r, ref, u, pg, rf, entries, name, row, newHref, nil)
}

// renderHome pinta la portada: con panel, ese documento en el sitio del README.
func (s *Server) renderHome(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, pg vbase.Page, rf vbase.RefInfo,
	entries []vcodigo.Entry, name string, row *vbase.DocsRow, newHref string, panel templ.Component) {
	p := ref.Project
	r = s.withIndex(r, p, rf.Tx)
	ctx := r.Context()
	// Lo que sale de jig y pasa por memo va antes del lote: nada puede quedarse con su candado mientras el lote espera.
	nav := s.navStatus(ctx, p)
	vm := vbase.HomeVM{Page: pg, Acerca: s.acercaFor(ctx, ref, rf, entries), Row: row, Panel: panel}
	var freeze *ui.Banner
	var closing map[string]bool
	var editHref string
	// Todo lo demás que la página pide a la base no depende entre sí (db.Juntas). Lo de la cabecera ya se leyó al entrar al
	// proyecto (entrada.go).
	reads := []func(context.Context) error{
		func(ctx context.Context) error { vm.Social = s.socialFor(ctx, ref, u, rf.Tx); return nil },
		func(ctx context.Context) error { vm.Home = s.homeExtra(ctx, ref, u, *pg.Status); return nil },
		func(ctx context.Context) error { vm.Talk = s.homeTalk(r.WithContext(ctx), ref); return nil },
		func(ctx context.Context) error { vm.Image = s.ownImageSrc(ctx, ref); return nil },
		func(ctx context.Context) error { vm.Health = s.codeHealth(ctx, ref, *pg.Status); return nil },
		func(ctx context.Context) error { vm.Clone = s.cloneWithoutAccount(ctx, ref); return nil },
		func(ctx context.Context) error { s.navCounts(ctx, p, nav); return nil },
	}
	if read, ok := ctx.Value(vbase.CtxFreeze{}).(func(context.Context) *ui.Banner); ok {
		reads = append(reads, func(ctx context.Context) error { freeze = read(ctx); return nil })
	}
	if p.Visibility != authz.VisPublic { // solo lo que no es público enseña si falta cerrarlo en jig
		reads = append(reads, func(ctx context.Context) error { closing = s.pendingCloses(ctx); return nil })
	}
	if panel == nil {
		reads = append(reads, func(ctx context.Context) error {
			editHref = s.editAccess(ctx, ref, u, rf, name, vbase.KindMarkdown, false).EditHref
			return nil
		})
	}
	_ = db.Juntas(ctx, reads...)
	ctx = context.WithValue(r.Context(), vbase.CtxNav{}, func(context.Context) map[string]string { return nav })
	ctx = context.WithValue(ctx, vbase.CtxFreeze{}, func(context.Context) *ui.Banner { return freeze })
	if p.Visibility != authz.VisPublic {
		ctx = context.WithValue(ctx, vbase.ClosingKey{}, func() map[string]bool { return closing })
	}
	r = r.WithContext(ctx)
	vm.Health.Personas = true
	if row == nil {
		vm.NewPageHref = newHref
	}
	if panel == nil {
		vm.Title = p.Name
		vm.Meta = s.metaCode(ref, u, "", rf.Tx, vm.Social, vm.Image, r)
		switch {
		case row != nil:
			vm.Panel = vbase.DocsPanel(s.readmePanel(ctx, ref, rf, name, row, editHref))
		default:
			l := vbase.CodeLinks{Base: ref.Base(), Tx: rf.Tx, AtTip: true}
			vm.ReadmeHref = l.File(name)
			vm.Readme = hideRepeatedTitle(s.readme(ctx, p, rf.Tx, name, "", l), p.Name)
			vm.Index = readmeIndex(vm.Readme)
			vm.EditHref = editHref
		}
	}
	s.render(w, r, http.StatusOK, vbase.HomeView(vm))
}

// renderDocPage pinta un documento con su dirección: en la portada o, sin README, solo con la fila.
func (s *Server) renderDocPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, pg vbase.Page, rf vbase.RefInfo,
	entries []vcodigo.Entry, name string, row *vbase.DocsRow, newHref string, panel templ.Component) {
	if name == "" {
		s.render(w, r, http.StatusOK, vbase.DocsPageView(pg, row, panel))
		return
	}
	s.renderHome(w, r, ref, u, pg, rf, entries, name, row, newHref, panel)
}

var reFirstHeading = regexp.MustCompile(`(?s)<h([2-6])\b([^>]*)>(.*?)</h[2-6]>`)

// hideRepeatedTitle deja solo para lectores de pantalla (y para su ancla) el título con el que empieza el README cuando repite
// el nombre del proyecto, que ya está en la fila de arriba. Antes del título solo puede haber envoltorios e imágenes (una
// portada `jh-hero`, un logotipo): si hay texto, el título encabeza un apartado y se queda a la vista.
func hideRepeatedTitle(doc, name string) string {
	m := reFirstHeading.FindStringSubmatchIndex(doc)
	if m == nil || doc[m[2]:m[3]] != "2" || strings.TrimSpace(reTag.ReplaceAllString(doc[:m[0]], "")) != "" {
		return doc
	}
	fold := func(t string) string { return strings.ToLower(strings.Join(strings.Fields(t), "")) }
	if fold(html.UnescapeString(reTag.ReplaceAllString(doc[m[6]:m[7]], ""))) != fold(name) {
		return doc
	}
	return doc[:m[0]] + `<h2 class="sr"` + doc[m[4]:]
}

var reHeading = regexp.MustCompile(`(?s)<h3\b[^>]*\sid="([^"]+)"[^>]*>(.*?)</h3>`)

// readmeIndex da el índice (los apartados `##`) cuando el documento es largo; en uno corto estorba.
func readmeIndex(doc string) []vbase.HomeHeading {
	found := reHeading.FindAllStringSubmatch(doc, -1)
	if len(found) < 4 || len(doc) < 4000 {
		return nil
	}
	out := make([]vbase.HomeHeading, 0, len(found))
	for _, m := range found {
		out = append(out, vbase.HomeHeading{ID: m[1], Text: strings.TrimSpace(html.UnescapeString(reTag.ReplaceAllString(m[2], "")))})
	}
	return out
}
