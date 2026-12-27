package web

import (
	"html"
	"net/http"
	"regexp"
	"strings"

	"github.com/a-h/templ"

	"jighub/internal/store"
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
		s.render(w, r, http.StatusOK, vbase.DocsPanel(s.readmePanel(ctx, ref, u, rf, name, row)))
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
	row, newHref, err := s.docsRow(ctx, ref, u, rf.Tx, entries, name, ref.Base()+"/")
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	s.renderHome(w, r, ref, u, pg, rf, entries, name, row, newHref, nil)
}

// renderHome pinta la portada: con panel, ese documento en el sitio del README.
func (s *Server) renderHome(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, pg vbase.Page, rf vbase.RefInfo,
	entries []vcodigo.Entry, name string, row *vbase.DocsRow, newHref string, panel templ.Component) {
	ctx, p := r.Context(), ref.Project
	_ = s.refreshInline(ctx, p, rf.Tx)
	vm := vbase.HomeVM{Page: pg, Social: s.socialFor(ctx, ref, u, rf.Tx), Home: s.homeExtra(ctx, ref, u, *pg.Status), Acerca: s.acercaFor(ctx, ref, rf, entries),
		Image: s.ownImageSrc(ctx, ref), Talk: s.homeTalk(r, ref), Clone: s.cloneWithoutAccount(ctx, ref), Row: row, Panel: panel}
	vm.Health = s.codeHealth(ctx, ref, *pg.Status)
	vm.Health.Personas = true
	if row == nil {
		vm.NewPageHref = newHref
	}
	if panel == nil {
		vm.Title = p.Name
		vm.Meta = s.metaCode(ref, u, "", rf.Tx, vm.Social, vm.Image, r)
		switch {
		case row != nil:
			vm.Panel = vbase.DocsPanel(s.readmePanel(ctx, ref, u, rf, name, row))
		default:
			l := vbase.CodeLinks{Base: ref.Base(), Tx: rf.Tx, AtTip: true}
			vm.ReadmeHref = l.File(name)
			vm.Readme = hideRepeatedTitle(s.readme(ctx, p, rf.Tx, name, "", l), p.Name)
			vm.Index = readmeIndex(vm.Readme)
			vm.EditHref = s.editAccess(ctx, ref, u, rf, name, vbase.KindMarkdown, false).EditHref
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
