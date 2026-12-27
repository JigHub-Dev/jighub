package web

// La fila de documentos de la portada: el README, los documentos de docs/ y las páginas de la wiki, juntos. Al abrir solo se
// leen el README y los nombres; cada documento se pide al pulsarlo (web/src/js/documentos.js) y tiene su propia dirección.

import (
	"context"
	"errors"
	"html"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
	"jighub/internal/wiki"
)

const (
	docsDir        = "docs"
	docsOrden      = "docs/orden.txt" // una ruta de docs/ o una dirección de la wiki por línea
	docsVistos     = 4                // pestañas a la vista; el resto, en «Más»
	docsTope       = 60               // documentos de docs/ que se listan como mucho
	docsSubTope    = 8                // subcarpetas de docs/ en las que se busca su README
	docPanelHeader = "Jh-Panel"       // con ella se pide solo el panel del documento
)

// docItem es un documento de la fila: Key es la ruta del repositorio o la dirección de la página de la wiki.
type docItem struct {
	Key, Label, Href string
	File, Pinned     bool
}

// docsRow arma la fila; current es la dirección que se está viendo. nil: solo hay README y la fila no sale. newHref es la
// de «Nueva página», vacía para quien no puede escribir.
func (s *Server) docsRow(ctx context.Context, ref vbase.ProjectRef, u *store.User, tx uint64, root []vcodigo.Entry, readme, current string) (row *vbase.DocsRow, newHref string, err error) {
	p := ref.Project
	files, order, err := s.docFiles(ctx, ref, tx, root)
	if err != nil {
		return nil, "", err
	}
	var pages []docItem
	wikiOn := !secciones.Off(p, secciones.Wiki)
	if wikiOn {
		list, err := s.wiki.List(ctx, p, wikiWho(u))
		if err != nil && !errors.Is(err, wiki.ErrNotFound) {
			return nil, "", err
		}
		for _, x := range list {
			if slices.Contains(wikiMenuSlugs, x.Slug) || slices.Contains(wikiFooterSlugs, x.Slug) {
				continue // son el menú y el pie de las demás, no documentos
			}
			pages = append(pages, docItem{Key: x.Slug, Label: wiki.PageName(x.Title), Href: wikiBase(ref) + "/" + x.Slug, Pinned: x.Pinned})
		}
		// Se ofrece a quien puede proponer cambios, que la portada ya sabe; quién escribe de verdad lo decide el formulario.
		if u != nil && !p.ArchivedAt.Valid && !secciones.ReadOnly(p, secciones.Wiki) && s.can(ctx, u, authz.ProjectPropose, ref) {
			newHref = wikiBase(ref) + "/nueva"
		}
	}
	if len(files)+len(pages) == 0 {
		return nil, newHref, nil
	}
	items := s.orderDocs(ctx, p, tx, order, files, pages)
	if readme != "" {
		items = append([]docItem{{Label: "README", Href: ref.Base() + "/"}}, items...)
	}
	row = &vbase.DocsRow{NewHref: newHref}
	if wikiOn {
		row.AllHref = wikiBase(ref)
	}
	for _, it := range items {
		row.All = append(row.All, vbase.DocTab{Label: it.Label, Href: it.Href, Current: it.Href == current})
		if it.File {
			row.Files = append(row.Files, it.Key)
		}
	}
	row.Tabs, row.More = splitTabs(row.All)
	return row, newHref, nil
}

// splitTabs reparte las pestañas entre la vista y «Más»; la que se está viendo nunca queda escondida.
func splitTabs(all []vbase.DocTab) (tabs, more []vbase.DocTab) {
	if len(all) <= docsVistos {
		return all, nil
	}
	tabs = slices.Clone(all[:docsVistos])
	more = slices.Clone(all[docsVistos:])
	if i := slices.IndexFunc(more, func(t vbase.DocTab) bool { return t.Current }); i >= 0 {
		tabs[docsVistos-1], more[i] = more[i], tabs[docsVistos-1]
	}
	return tabs, more
}

// docFiles son los documentos de docs/: sus .md y el README de cada subcarpeta. order es el archivo que fija el orden, si está.
// Se vuelven a leer solo cuando cambia algo dentro de docs/.
func (s *Server) docFiles(ctx context.Context, ref vbase.ProjectRef, tx uint64, root []vcodigo.Entry) (out []docItem, order *vcodigo.Entry, err error) {
	i := slices.IndexFunc(root, func(e vcodigo.Entry) bool { return e.Dir && e.Name == docsDir })
	if tx == 0 || i < 0 {
		return nil, nil, nil
	}
	p := ref.Project
	key := "docsfila:" + s.ambito(ctx, p) + ":" + strconv.FormatUint(root[i].LastTx, 10)
	found, err := memo(s.cache, key, forever, func() ([]vcodigo.Entry, error) { return s.readDocs(ctx, p, tx) })
	if err != nil {
		return nil, nil, err
	}
	for _, e := range found {
		if e.Path == docsOrden {
			order = &e
			continue
		}
		out = append(out, docItem{Key: e.Path, Label: s.docTitle(ctx, p, tx, e), Href: docHref(ref, e.Path), File: true})
	}
	return out, order, nil
}

// readDocs lista los documentos de docs/ y su archivo de orden, apuntando en la lista del @N lo que pide: el conteo de
// lenguajes y la descarga no vuelven a pedir esas carpetas.
func (s *Server) readDocs(ctx context.Context, p store.Project, tx uint64) ([]vcodigo.Entry, error) {
	leido := s.arbolLeido(ctx, p, tx)
	defer leido.guarda()
	entries, err := s.treeSeen(ctx, leido, p, tx, docsDir)
	if err != nil {
		return nil, err
	}
	var found []vcodigo.Entry
	var order []vcodigo.Entry
	subs := 0
	for _, e := range entries {
		switch {
		case e.Symlink:
		case e.Dir:
			if subs >= docsSubTope {
				continue
			}
			subs++
			inner, err := s.treeSeen(ctx, leido, p, tx, e.Path)
			if err != nil {
				return nil, err
			}
			if name := readmeName(inner); isDocFile(name) {
				found = append(found, inner[slices.IndexFunc(inner, func(x vcodigo.Entry) bool { return x.Name == name })])
			}
		case e.Path == docsOrden:
			order = []vcodigo.Entry{e}
		case isDocFile(e.Name):
			found = append(found, e)
		}
	}
	slices.SortFunc(found, func(a, b vcodigo.Entry) int { return strings.Compare(strings.ToLower(a.Path), strings.ToLower(b.Path)) })
	if len(found) > docsTope {
		found = found[:docsTope]
	}
	return append(found, order...), nil
}

func isDocFile(name string) bool {
	ext := strings.ToLower(path.Ext(name))
	return ext == ".md" || ext == ".markdown"
}

func docHref(ref vbase.ProjectRef, file string) string {
	return ref.Base() + "/docs/" + vbase.EscPath(strings.TrimPrefix(file, docsDir+"/"))
}

// orderDocs aplica el orden: lo que liste docs/orden.txt, en ese orden; después, las páginas fijadas, los archivos y las
// demás páginas.
func (s *Server) orderDocs(ctx context.Context, p store.Project, tx uint64, order *vcodigo.Entry, files, pages []docItem) []docItem {
	var all []docItem
	for _, x := range pages {
		if x.Pinned {
			all = append(all, x)
		}
	}
	all = append(all, files...)
	for _, x := range pages {
		if !x.Pinned {
			all = append(all, x)
		}
	}
	if order == nil {
		return all
	}
	key := "docorden:" + s.ambito(ctx, p) + ":" + strconv.FormatUint(order.LastTx, 10)
	lines, err := memo(s.cache, key, forever, func() ([]string, error) {
		b, _, err := s.jd.ReadFile(ctx, p.JigdProject, tx, order.Path, 16<<10)
		if err != nil {
			return nil, err
		}
		var out []string
		for line := range strings.Lines(string(b)) {
			if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
				out = append(out, line)
			}
		}
		return out, nil
	})
	if err != nil {
		return all
	}
	rank := func(x docItem) int {
		for i, l := range lines {
			if l == x.Key || x.File && docsDir+"/"+l == x.Key {
				return i
			}
		}
		return len(lines)
	}
	slices.SortStableFunc(all, func(a, b docItem) int { return rank(a) - rank(b) })
	return all
}

// docTitle es el primer encabezado del documento, o el nombre del archivo. Se vuelve a leer solo cuando el archivo cambia.
func (s *Server) docTitle(ctx context.Context, p store.Project, tx uint64, e vcodigo.Entry) string {
	key := "doctitulo:" + s.ambito(ctx, p) + ":" + e.Path + ":" + strconv.FormatUint(e.LastTx, 10)
	title, err := memo(s.cache, key, forever, func() (string, error) {
		b, _, err := s.jd.ReadFile(ctx, p.JigdProject, tx, e.Path, 512<<10)
		var big *jigd.ContentTooLarge
		if errors.As(err, &big) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		return firstHeading(string(b)), nil
	})
	if err == nil && title != "" {
		return title
	}
	name := strings.TrimSuffix(path.Base(e.Path), path.Ext(e.Path))
	if strings.EqualFold(name, "README") {
		name = path.Base(path.Dir(e.Path))
	}
	return name
}

var (
	reDocHTMLHeading = regexp.MustCompile(`(?is)^\s*<h[1-6][^>]*>(.*?)</h[1-6]>`)
	reDocImage       = regexp.MustCompile(`!\[[^\]]*\]\([^)]*\)`)
	reDocLink        = regexp.MustCompile(`\[([^\]]*)\](\([^)]*\)|\[[^\]]*\])`)
)

// firstHeading es el texto del primer encabezado de un markdown, saltando la cabecera YAML y los bloques de código.
func firstHeading(doc string) string {
	lines := strings.Split(doc, "\n")
	i := 0
	if len(lines) > 0 && strings.TrimSpace(lines[0]) == "---" {
		for i = 1; i < len(lines) && strings.TrimSpace(lines[i]) != "---"; i++ {
		}
		i++
	}
	fence := ""
	prev := ""
	for ; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if fence != "" {
			if strings.HasPrefix(line, fence) {
				fence = ""
			}
			continue
		}
		var t string
		switch {
		case strings.HasPrefix(line, "```"), strings.HasPrefix(line, "~~~"):
			fence, prev = line[:3], ""
			continue
		case strings.HasPrefix(line, "#"):
			rest := strings.TrimLeft(line, "#")
			if len(line)-len(rest) > 6 || rest != "" && rest[0] != ' ' && rest[0] != '\t' {
				prev = line
				continue
			}
			t = strings.TrimRight(strings.TrimSpace(rest), " #")
		case prev != "" && line != "" && strings.Trim(line, "=") == "":
			t = prev
		case reDocHTMLHeading.MatchString(line):
			t = reDocHTMLHeading.FindStringSubmatch(line)[1]
		default:
			prev = line
			continue
		}
		if t = plainTitle(t); t != "" {
			return t
		}
		prev = ""
	}
	return ""
}

// plainTitle quita el formato de un encabezado y lo acorta.
func plainTitle(t string) string {
	t = reDocImage.ReplaceAllString(t, "")
	t = reDocLink.ReplaceAllString(t, "$1")
	t = reTag.ReplaceAllString(t, "")
	t = strings.NewReplacer("`", "", "**", "", "__", "", "*", "").Replace(html.UnescapeString(t))
	t = strings.Join(strings.Fields(t), " ")
	if utf8.RuneCountInString(t) > 60 {
		t = strings.TrimSpace(string([]rune(t)[:59])) + "…"
	}
	return t
}

// docLinks hace que un enlace a otro documento de la fila lleve a su lectura en la portada y no a la vista del archivo.
func docLinks(doc string, ref vbase.ProjectRef, l vbase.CodeLinks, tx uint64, row *vbase.DocsRow, readme string) string {
	if row == nil || doc == "" {
		return doc
	}
	from := l.FileBase(tx) + "/"
	swap := func(file, to string) {
		for _, end := range []string{`"`, "#"} {
			doc = strings.ReplaceAll(doc, `href="`+from+vbase.EscPath(file)+end, `href="`+to+end)
		}
	}
	for _, f := range row.Files {
		swap(f, docHref(ref, f))
	}
	if readme != "" {
		swap(readme, ref.Base()+"/")
	}
	return doc
}

// frontOf lee lo que la portada y los documentos comparten: la punta, la raíz y el README.
func (s *Server) frontOf(ctx context.Context, ref vbase.ProjectRef, u *store.User) (pg vbase.Page, rf vbase.RefInfo, root []vcodigo.Entry, readme string, err error) {
	if pg, err = s.projectPage(ctx, ref, u, "inicio", textos.ComunInicio.T(ctx)); err != nil {
		return
	}
	rf = vbase.RefInfo{Tx: pg.Status.Tip, Tip: pg.Status.Tip, AtTip: true}
	if rf.Tx > 0 {
		if root, err = s.treeMemo(ctx, ref.Project, rf.Tx, ""); err != nil {
			return
		}
	}
	return pg, rf, root, readmeName(root), nil
}

// wantsPanel dice si se pide solo el panel de un documento; la respuesta depende de ello.
func wantsPanel(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Add("Vary", docPanelHeader)
	return r.Header.Get(docPanelHeader) != ""
}

// readmePanel es el README como panel de la fila.
func (s *Server) readmePanel(ctx context.Context, ref vbase.ProjectRef, u *store.User, rf vbase.RefInfo, readme string, row *vbase.DocsRow) vbase.DocPanel {
	l := vbase.CodeLinks{Base: ref.Base(), Tx: rf.Tx, AtTip: true}
	doc := hideRepeatedTitle(s.readme(ctx, ref.Project, rf.Tx, readme, "", l), ref.Project.Name)
	doc = docLinks(doc, ref, l, rf.Tx, row, readme)
	return vbase.DocPanel{
		Path: ref.Base() + "/", Title: ref.Project.Name, Label: "README", Body: doc, FileHref: l.File(readme),
		Index: readmeIndex(doc), HistoryHref: l.History(readme),
		EditHref: s.editAccess(ctx, ref, u, rf, readme, vbase.KindMarkdown, false).EditHref,
	}
}

// docPage es un documento de docs/ con su dirección: la portada con él en el sitio del README.
func (s *Server) docPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, p := r.Context(), ref.Project
	rel, err := cleanPath(r.PathValue("path"))
	if err != nil || rel == "" || !isDocFile(rel) {
		s.notFound(w, r)
		return
	}
	file := docsDir + "/" + rel
	panelOnly := wantsPanel(w, r)
	pg, rf, root, readme, err := s.frontOf(ctx, ref, u)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if rf.Tx == 0 {
		s.notFound(w, r)
		return
	}
	info, err := s.catMemo(ctx, p, rf.Tx, file)
	if jigd.IsNotFound(err) || err == nil && info.Kind != "file" {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	row, newHref, err := s.docsRow(ctx, ref, u, rf.Tx, root, readme, docHref(ref, file))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	l := vbase.CodeLinks{Base: ref.Base(), Tx: rf.Tx, AtTip: true}
	title := s.docTitle(ctx, p, rf.Tx, vcodigo.Entry{Path: file, LastTx: rf.Tx})
	doc := docLinks(s.readme(ctx, p, rf.Tx, file, path.Dir(file), l), ref, l, rf.Tx, row, readme)
	panel := vbase.DocPanel{
		Path: docHref(ref, file), Title: title + " · " + p.Name, Label: title, Body: doc, FileHref: l.File(file),
		Index: readmeIndex(doc), HistoryHref: l.History(file),
		EditHref: s.editAccess(ctx, ref, u, rf, file, vbase.KindMarkdown, false).EditHref,
	}
	if panelOnly {
		s.render(w, r, http.StatusOK, vbase.DocsPanel(panel))
		return
	}
	pg.Title = panel.Title
	s.renderDocPage(w, r, ref, u, pg, rf, root, readme, row, newHref, vbase.DocsPanel(panel))
}
