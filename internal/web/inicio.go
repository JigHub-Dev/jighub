package web

import (
	"html"
	"net/http"
	"regexp"
	"strings"

	"jighub/internal/store"
)

// Inicio (`/{org}/{proj}/`) es la portada del proyecto y está hecha para leer: el README como protagonista y «Acerca de» al lado.
// Los archivos viven en Código (`/arbol/`).

// HomeVM es el dato de Inicio.
type HomeVM struct {
	Page
	Social     *SocialVM
	Health     CodeHealth
	Acerca     *AcercaVM
	Home       *HomeExtra
	Readme     string        // HTML seguro; vacío si no hay README
	Index      []HomeHeading // solo si el README es largo
	EditHref   string        // «Editar», para quien puede
	Write      string        // «Añade un README», para quien puede y el proyecto no tiene
	ReadmeHref string        // el archivo, por si el README no se puede pintar
	Image      string        // la imagen propia del proyecto, para la cabecera; vacía si no subieron ninguna
	Talk       []HomeTalk    // discusiones fijadas y anuncios recientes (inicio_discusiones.go)
}

// HomeHeading es una entrada del índice del README.
type HomeHeading struct {
	ID, Text string
	Level    int // sangría en el índice de un archivo (code_indice.go)
}

func (s *Server) homePage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "inicio", "Inicio")
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	// A la portada llega quien no puede entrar en otra página (deny): sin esto el aviso salía en la siguiente que abriera.
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	p := ref.Project
	rf := RefInfo{Tx: pg.Status.Tip, Tip: pg.Status.Tip, AtTip: true}
	var entries []Entry
	if rf.Tx > 0 {
		if entries, err = s.treeMemo(ctx, p, rf.Tx, ""); err != nil {
			s.jigdFail(w, r, err)
			return
		}
	}
	// Sin README en la raíz no hay Inicio: la portada es el código (sin Inicio en las pestañas, navegacion.go), y un proyecto
	// sin ningún archivo enseña los primeros pasos.
	name := readmeName(entries)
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
	_ = s.refreshInline(ctx, p, rf.Tx)
	vm := HomeVM{Page: pg, Social: s.socialFor(ctx, ref, u, rf.Tx), Home: s.homeExtra(ctx, ref, u, *pg.Status), Acerca: s.acercaFor(ctx, ref, rf, entries),
		Image: s.ownImageSrc(ctx, ref), Talk: s.homeTalk(r, ref)}
	vm.Title = p.Name
	vm.Health = s.codeHealth(ctx, ref, *pg.Status)
	vm.Health.Personas = true
	l := codeLinks{Base: ref.Base(), Tx: rf.Tx, AtTip: true}
	vm.ReadmeHref = l.File(name)
	vm.Readme = hideRepeatedTitle(s.readme(ctx, p, rf.Tx, name, "", l), p.Name)
	vm.Index = readmeIndex(vm.Readme)
	vm.EditHref = s.editAccess(ctx, ref, u, rf, name, KindMarkdown, false).EditHref
	vm.Meta = s.metaCode(ref, u, "", rf.Tx, vm.Social, r)
	s.render(w, r, http.StatusOK, homeView(vm))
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
func readmeIndex(doc string) []HomeHeading {
	found := reHeading.FindAllStringSubmatch(doc, -1)
	if len(found) < 4 || len(doc) < 4000 {
		return nil
	}
	out := make([]HomeHeading, 0, len(found))
	for _, m := range found {
		out = append(out, HomeHeading{ID: m[1], Text: strings.TrimSpace(html.UnescapeString(reTag.ReplaceAllString(m[2], "")))})
	}
	return out
}
