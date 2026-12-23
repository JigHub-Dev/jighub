package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/blame"
	"jighub/internal/highlight"
	"jighub/internal/histlineas"
	"jighub/internal/index"
	"jighub/internal/jigd"
	"jighub/internal/marcado"
	"jighub/internal/md"
	"jighub/internal/ocultos"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/tope"
)

// Código: explorador de carpetas y vista de archivo en cualquier @N. Las rutas aceptan un primer segmento `@N`
// (`/arbol/@35/src`, `/archivo/@35/src/a.go`) que fija el estado del tronco que se mira; sin él se mira la punta.
// Un @N es inmutable, así que todo lo que cuelga de él (árbol, README, texto resaltado, autoría) se guarda sin vencer.

// RefInfo dice qué @N se está mirando.
type RefInfo struct {
	Tx    uint64
	Tip   uint64
	AtTip bool // se pidió sin @N: la página sigue a la punta
}

// splitRef separa un `@N/` inicial de una ruta. ok es false si el @N está mal escrito.
func splitRef(p string) (tx uint64, hasRef bool, rest string, ok bool) {
	p = strings.TrimPrefix(p, "/")
	first, rest, _ := strings.Cut(p, "/")
	if strings.HasPrefix(first, "@") {
		n, err := strconv.ParseUint(first[1:], 10, 64)
		if err != nil || n == 0 {
			return 0, false, "", false
		}
		return n, true, rest, true
	}
	return 0, false, p, true
}

// escPath escapa cada segmento de una ruta para ponerla en una dirección.
func escPath(p string) string {
	if p == "" {
		return ""
	}
	segs := strings.Split(p, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

// codeLinks arma las direcciones de la experiencia de Código para un proyecto, un tronco y un @N. En la punta de principal las
// direcciones no llevan @N (siguen a la punta); en otro tronco siempre llevan `tronco@N` o `tronco@tip` (code_troncos.go). `Perma`
// siempre lleva el @N.
type codeLinks struct {
	Base  string
	Trunk string // "" es principal
	Tx    uint64
	AtTip bool
}

// seg es el primer segmento de la dirección: `@N`, `tronco@N`, `tronco@tip`, o vacío en la punta de principal.
func (l codeLinks) seg() string {
	switch {
	case l.Trunk != "" && l.AtTip:
		return tipSeg(l.Trunk)
	case l.Trunk == "" && l.AtTip:
		return ""
	}
	return refSeg(l.Trunk, l.Tx)
}

func (l codeLinks) at() string {
	if s := l.seg(); s != "" {
		return s + "/"
	}
	return ""
}

// Tree es la página de una carpeta.
func (l codeLinks) Tree(p string) string {
	if p == "" {
		return l.Base + "/arbol/" + l.seg()
	}
	return l.Base + "/arbol/" + l.at() + escPath(p)
}

// File es la página de un archivo.
func (l codeLinks) File(p string) string { return l.Base + "/archivo/" + l.at() + escPath(p) }

// History es la historia de un archivo hasta este @N.
func (l codeLinks) History(p string) string {
	h := l.Base + "/historia/" + escPath(p)
	if s := l.seg(); s != "" {
		h += "?hasta=" + s
	}
	return h
}

// PermaFile y PermaTree llevan siempre @N: son los enlaces que se copian.
func (l codeLinks) PermaFile(p string) string {
	return l.Base + "/archivo/" + refSeg(l.Trunk, l.Tx) + "/" + escPath(p)
}

func (l codeLinks) PermaTree(p string) string {
	return l.Base + "/arbol/" + refSeg(l.Trunk, l.Tx) + "/" + escPath(p)
}

// Raw es el contenido crudo de un archivo en el @N exacto.
func (l codeLinks) Raw(p string) string {
	return l.Base + "/crudo/" + refSeg(l.Trunk, l.Tx) + "/" + escPath(p)
}

func txHref(base string, tx uint64) string { return base + "/cambio/" + strconv.FormatUint(tx, 10) }

// resolveRef valida el @N pedido contra la punta. Devuelve false si ya respondió con un error.
func (s *Server) resolveRef(w http.ResponseWriter, r *http.Request, st Status, tx uint64, hasRef bool) (RefInfo, bool) {
	if !hasRef {
		return RefInfo{Tx: st.Tip, Tip: st.Tip, AtTip: true}, true
	}
	if tx > st.Tip {
		s.fail(w, r, http.StatusNotFound, "Ese @"+strconv.FormatUint(tx, 10)+" todavía no existe", "El tronco va en @"+strconv.FormatUint(st.Tip, 10)+". Mira la punta o elige un @N entre 1 y @"+strconv.FormatUint(st.Tip, 10)+".")
		return RefInfo{}, false
	}
	return RefInfo{Tx: tx, Tip: st.Tip}, true
}

// LastChange es el último cambio que tocó una entrada del árbol.
type LastChange struct {
	Tx     uint64
	Agent  string
	Motive string
	At     time.Time
}

// ensurePaths pone al día, con tope, el índice de rutas hasta tx. Devuelve si quedó al día.
func (s *Server) ensurePaths(ctx context.Context, p store.Project, tx uint64) bool {
	if tx == 0 { // tronco vacío: no hay nada que indexar
		return true
	}
	upToDate := func() bool {
		st, err := s.q.GetIndexState(ctx, p.ID)
		return err == nil && uint64(st.TouchTip) >= tx
	}
	if upToDate() {
		return true
	}
	_ = s.refresh(ctx, p)
	if _, err := memo(s.cache, "paths:"+jigKey(p), time.Second, func() (struct{}, error) {
		cctx, cancel := context.WithTimeout(ctx, 6*time.Second)
		defer cancel()
		_, _, err := index.RefreshPaths(cctx, s.q, s.jd, p, 80)
		return struct{}{}, err
	}); err != nil && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
		slog.Warn("índice de rutas sin poner al día", "proyecto", p.Slug, "error", err) // la pantalla lo dice; el motivo queda aquí
	}
	return upToDate()
}

// records trae del índice del tronco las fichas de varios @N a la vez.
func (s *Server) records(ctx context.Context, p store.Project, txs []int64) (map[int64]store.TrunkIndex, error) {
	out := map[int64]store.TrunkIndex{}
	if len(txs) == 0 {
		return out, nil
	}
	rows, err := s.q.GetTrunkRecords(ctx, store.GetTrunkRecordsParams{ProjectID: p.ID, Txs: txs})
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		out[r.Tx] = r
	}
	return out, nil
}

// ---------- carpeta ----------

// EntryRow es una fila del explorador.
type EntryRow struct {
	Entry
	Href  string
	Chain []Crumb   // carpeta compactada `a/b/c/`: un tramo por carpeta, cada uno con su enlace (code_navegacion.go)
	Zone  *ZoneNote // la ruta cae en una zona protegida; nil si no hay dato
}

// CodeVM es el dato de la raíz del árbol y de cualquier carpeta.
type CodeVM struct {
	Page
	Ref        RefInfo
	L          codeLinks
	Path       string
	Rows       []EntryRow
	Readme     string // HTML seguro
	ReadmeName string
	ReadmeHref string
	Parent     string
	Segments   []Crumb
	Perma      string
	Copias     CopiasVM   // lo que el menú «Más» deja copiar (code_copiar.go)
	Health     CodeHealth // estado de las pruebas junto al selector (code_portada.templ)
	Create     EditAccess // «Crear archivo» (code_edicion.go)
	Zone       *ZoneNote  // la carpeta que se mira cae en una zona protegida
	Front      *HomeVM    // la raíz sin README es la portada del proyecto: fila del proyecto y «Acerca de» (inicio.go)
	About      *AcercaVM  // «Acerca de» de la raíz de otro tronco
	Pag        FolderPage // qué tramo de las entradas se pinta (code_paginas.go)
}

func (s *Server) codeDir(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	s.codeList(w, r, ref, u, r.PathValue("path"), false)
}

// codeList pinta una carpeta. Con home es `/{org}/{proj}/` de un proyecto sin README, que muestra la raíz como portada.
func (s *Server) codeList(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, raw string, home bool) {
	ctx, ref, cr, ok := s.codeRefOf(w, r, ref, raw)
	if !ok {
		return
	}
	tx, hasRef, rel := cr.Tx, cr.HasRef, cr.Rest
	rel, err := cleanPath(rel)
	if err != nil {
		s.notFound(w, r)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "codigo", "Código")
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	rf, ok := s.resolveRef(w, r, *pg.Status, tx, hasRef)
	if !ok {
		return
	}
	p := ref.Project
	head, err := s.folderHead(ctx, p, rf.Tx, rel)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			here := codeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: rf.Tx, AtTip: rf.AtTip}
			if info, cerr := s.catMemo(ctx, p, rf.Tx, rel); rel != "" && cerr == nil && info.Kind != "dir" { // es un archivo
				http.Redirect(w, r, here.File(rel), http.StatusSeeOther)
				return
			}
			s.lostPath(ctx, w, r, p, here, rf.Tx, rel, true)
			return
		}
		s.jigdFail(w, r, err)
		return
	}
	name, err := s.folderReadme(ctx, p, rf.Tx, rel, head)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	front := rel == "" && ref.Trunk == "" && !hasRef && head.Total > 0 && name == ""
	if front && !home { // sin README, la raíz del código es la portada: una sola dirección
		http.Redirect(w, r, ref.Base()+"/", http.StatusFound)
		return
	}
	l := codeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: rf.Tx, AtTip: rf.AtTip}
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	if home { // sin README esta es la portada del proyecto: recibe el aviso de s.finish, como la otra (inicio.go)
		if kind, text := s.avisoTake(w, r); text != "" {
			pg.Flash, pg.FlashKind = text, kind
		}
	}
	vm := CodeVM{Page: pg, Ref: rf, L: l, Path: rel, Perma: l.PermaTree(rel)}
	vm.Copias = copiasDe(s.cfg.BaseURL, strings.TrimPrefix(ref.Base(), "/"), l, rel, true)
	vm.Create = s.editAccess(ctx, ref, u, rf, rel, "", true)
	vm.Title = "Código · " + p.Name
	if rel != "" {
		vm.Title = path.Base(rel) + " · " + p.Name
		vm.Parent = path.Dir(rel)
		if vm.Parent == "." {
			vm.Parent = ""
		}
		vm.Segments = s.pathCrumbs(l, rel, false)
	}
	vm.Health = s.codeHealth(ctx, ref, *pg.Status)
	_ = s.refreshInline(ctx, p, rf.Tx) // la historia y la autoría que se abren desde aquí salen del índice del tronco
	folder := l.Tree(rel)
	if front { // la portada es la raíz: su dirección de carpeta redirige y perdería la página
		folder = ref.Base() + "/"
	}
	from, to, pag := folderBounds(head.Total, r.URL.Query().Get("pagina"), folder)
	shown, err := s.folderSlice(ctx, p, rf.Tx, rel, head, from, to)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pag.ByName = !head.Whole()
	vm.Pag = pag
	chains := s.compactRows(ctx, p, rf.Tx, shown)
	zonePaths := make([]string, 0, len(shown)+1)
	if rel != "" {
		zonePaths = append(zonePaths, rel)
	}
	for _, e := range shown {
		zonePaths = append(zonePaths, e.Path)
	}
	zones := s.badgeZones(ctx, p, zonePaths) // lo que no se sepa va sin insignia
	vm.Zone = zones.Note(rel)
	for _, e := range shown {
		row := EntryRow{Entry: e, Zone: zones.Note(e.Path)}
		if e.Dir {
			row.Href = l.Tree(e.Path)
			if ch := chains[e.Path]; len(ch) > 1 {
				row.Chain = chainCrumbs(l, ch)
				row.Href = row.Chain[len(row.Chain)-1].Href
			}
		} else {
			row.Href = l.File(e.Path)
		}
		vm.Rows = append(vm.Rows, row)
	}
	if name != "" && (rel != "" || ref.Trunk != "") { // el README de la raíz de principal es Inicio (inicio.go)
		vm.ReadmeName = name
		vm.ReadmeHref = l.File(path.Join(rel, name))
		vm.Readme = s.readme(ctx, p, rf.Tx, path.Join(rel, name), rel, l)
	}
	if rel == "" && ref.Trunk != "" && !hasRef && head.Total > 0 { // la raíz de otro tronco lleva su «Acerca de»
		root, err := s.treeMemo(ctx, p, rf.Tx, "")
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		vm.About = s.acercaFor(ctx, ref, rf, root)
	}
	var social *SocialVM
	if front {
		root, err := s.treeMemo(ctx, p, rf.Tx, "") // «Acerca de» mira toda la raíz: licencia y lenguajes
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		social = s.socialFor(ctx, ref, u, rf.Tx)
		vm.Title = p.Name
		vm.Front = &HomeVM{Page: vm.Page, Social: social, Home: s.homeExtra(ctx, ref, u, *pg.Status), Acerca: s.acercaFor(ctx, ref, rf, root),
			Write: s.editAccess(ctx, ref, u, rf, "", "", true).CreateHref, Image: s.ownImageSrc(ctx, ref), Talk: s.homeTalk(r, ref)}
	}
	if ref.Trunk == "" { // otro tronco no se indexa en buscadores: sin metadatos es noindex
		vm.Meta = s.metaCode(ref, u, rel, rf.Tx, social, r)
	}
	s.render(w, r, http.StatusOK, codePage(vm))
}

func readmeName(entries []Entry) string {
	for _, want := range append([]string{"readme.md", "readme.markdown", "readme"}, plainReadmeNames...) {
		for _, e := range entries {
			if !e.Dir && !e.Symlink && strings.ToLower(e.Name) == want {
				return e.Name
			}
		}
	}
	return ""
}

// isMarkdown dice si la ruta se enseña pintada como markdown.
func isMarkdown(p string) bool { return md.IsFile(p) }

// readme renderiza un markdown del proyecto con sus enlaces relativos resueltos en el mismo @N; un README de otro formato de
// texto sale tal cual (code_readme_texto.go).
func (s *Server) readme(ctx context.Context, p store.Project, tx uint64, file, dir string, l codeLinks) string {
	key := fmt.Sprintf("md:%s:%s:%d:%s", highlight.ClassPrefix, scopeKey(ctx, p), tx, file) + visitorKey(ctx)
	v, err := memo(s.cache, key, forever, func() (readmeOut, error) {
		b, _, err := s.jd.ReadFile(ctx, p.JigdProject, tx, file, 512<<10)
		if err != nil {
			return readmeOut{}, err
		}
		asMarkup := isMarkup(file) && utf8.Valid(b) && len(b) < 512<<10
		if plainReadme(file) && !asMarkup {
			out, ok := readmeText(b, len(b) >= 512<<10)
			if !ok {
				return readmeOut{}, errors.New("no es texto")
			}
			return readmeOut{HTML: out}, nil
		}
		if !utf8.Valid(b) {
			return readmeOut{}, errors.New("no es texto")
		}
		if asMarkup {
			b = marcado.Converter(file)(b)
		}
		_, release, err := tope.Heavy.Reserve(ctx, readmeMemory(b))
		if err != nil {
			return readmeOut{}, err
		}
		defer release()
		out, err := md.RenderReadme(b, md.HTMLOptions{
			Ctx:      ctx,
			Dir:      dir,
			FileBase: l.fileBase(tx),
			RawBase:  l.rawBase(tx),
			Full:     l.rawBase(tx) + "/" + escPath(file),

			FrontMatter: !asMarkup,
		})
		return readmeResult(out, err)
	})
	if err != nil {
		return ""
	}
	return md.CopyButtons(v.HTML)
}

// visitorKey separa en la memoria lo que pide una visita sin sesión de lo de una cuenta: a la visita las fórmulas pueden
// salirle sin dibujar, y quien tiene cuenta no debe recibir esa pintada por esperar a la vez.
func visitorKey(ctx context.Context) string {
	if _, _, anon := tope.Who(ctx); anon {
		return ":visita"
	}
	return ""
}

// readmeOut es un README pintado. Uno a medias (sin sitio, sin su HTML) no se guarda, y quien esperaba el mismo lo recibe igual.
type readmeOut struct {
	HTML          string
	Partial, Text bool // Text: además es solo el texto
}

// Degraded hace que memo no lo guarde.
func (o readmeOut) Degraded() bool { return o.Partial }

func readmeResult(out string, err error) (readmeOut, error) {
	if errors.Is(err, md.ErrBusy) {
		return readmeOut{HTML: out, Partial: true, Text: !errors.Is(err, md.ErrNoColor)}, nil
	}
	return readmeOut{HTML: out}, err
}

// pathCrumbs son las migas de una ruta. Con includeLast el último tramo también es enlace (carpetas).
func (s *Server) pathCrumbs(l codeLinks, rel string, includeLast bool) []Crumb {
	var out []Crumb
	acc := ""
	parts := strings.Split(rel, "/")
	for i, p := range parts {
		acc = path.Join(acc, p)
		c := Crumb{Label: p}
		if i < len(parts)-1 || includeLast {
			c.Href = l.Tree(acc)
		}
		out = append(out, c)
	}
	return out
}

// ---------- archivo ----------

// FileKind es cómo se muestra un archivo.
type FileKind string

const (
	KindText     FileKind = "texto"
	KindMarkdown FileKind = "markdown"
	KindImage    FileKind = "imagen"
	KindBinary   FileKind = "binario"
	KindHuge     FileKind = "grande"
	KindLink     FileKind = "enlace"
)

// BlameLine es lo que se pinta en la columna de autoría de una línea.
type BlameLine struct {
	Tx     uint64
	Head   bool // primera línea de un bloque del mismo cambio
	Count  int  // líneas del bloque (solo en Head)
	Agent  string
	Motive string
	At     time.Time
	Href   string
	// Prior es la dirección del archivo en el @N anterior al cambio del bloque (con la línea del bloque); si no hay, NoPrior dice por qué.
	Prior   string
	NoPrior string
	// Skipped es el cambio de solo formato que se saltó para llegar a Tx; 0 si ninguno (code_autoria_formato.go).
	Skipped uint64
	// MovedBy es el cambio que trajo la línea tal cual de MovedFrom (línea MovedLine); 0 si no se movió (code_autoria_movidas.go).
	MovedBy   uint64
	MovedFrom string
	MovedLine int
}

// BlameState dice en qué punto está la autoría de la página.
type BlameState string

const (
	BlameReady   BlameState = "lista"
	BlameWaiting BlameState = "calculando"
	BlameNone    BlameState = "ninguna" // no aplica (binario, enorme, sin índice)
	BlameFailed  BlameState = "error"
)

// FileVM es el dato de la vista de un archivo.
type FileVM struct {
	Page
	Ref        RefInfo
	L          codeLinks
	Path       string
	Name       string
	Parent     string
	Kind       FileKind
	Info       jigd.CatInfo
	Size       int64
	Lang       string
	Lines      []string      // HTML seguro, uno por línea
	Ocultos    ocultos.Found // caracteres que no se ven o reordenan el texto (internal/ocultos); van marcados en Lines
	NLines     int
	Cols       int // columnas de la línea más larga (para el ancho)
	Chunks     int
	Shown      int           // líneas mostradas si el archivo es enorme
	First      int           // líneas que hay antes de la primera mostrada (un archivo por partes)
	Part       int           // ?parte= pedida
	Parts      *PartsVM      // por dónde va quien lee un archivo grande; nil si no va por partes
	Rendered   string        // markdown renderizado
	Encoding   string        // cómo estaba escrito un texto que no es UTF-8 y se muestra convertido (code_codificacion.go)
	LFS        bool          // es un puntero de Git LFS: el contenido no está aquí (code_lfs.go)
	LFSSize    int64         // lo que el puntero dice que pesa
	Index      []HomeHeading // sus encabezados (code_indice.go)
	Waiting    bool          // un .md que sale como código porque el pintor no tuvo sitio: la página lo vuelve a pedir
	Source     bool          // se pidió el código de un markdown
	Target     string        // destino de un enlace simbólico
	TargetHref string        // su dirección, si está dentro del proyecto
	Perma      string
	Copias     CopiasVM    // lo que la barra del archivo deja copiar (code_copiar.go)
	Talks      string      // de dónde se cargan las conversaciones abiertas que enlazan sus líneas (code_hablan.go)
	Author     *LastChange // quién escribió esta versión
	// AuthorPending: el índice de rutas todavía no llega a este @N, así que aún no se sabe quién la escribió.
	AuthorPending bool
	Version       uint64
	Touches       int
	Blame         []BlameLine
	Shares        []autoria.LineShare // cuántas líneas tiene cada agente (con la autoría lista)
	BState        BlameState
	BNote         string
	BPoll         string // dirección que sondea la autoría mientras se calcula
	Tries         int
	Syms          bool        // el lenguaje del archivo se indexa: hay panel de símbolos y nombres clicables
	SymsPending   bool        // al índice de este @N le faltan archivos: algunos nombres aún no son enlaces
	Ambitos       string      // líneas donde empieza cada función o tipo del archivo, para el encabezado fijo (cabecera-fija.js)
	V             VisorVM     // lo que añaden los visores de archivo (code_visores.go)
	Zone          *ZoneNote   // nota de zona protegida (zonas.go); nil si la ruta no está en una
	Owners        *FileOwners // quién lo revisa según CODEOWNERS; nil si nadie
	OwnersIssues  []string    // viendo CODEOWNERS y pudiendo arreglarlo: lo que no hará lo esperado
	Licencia      *LicenciaResumenVM
	PlantillaMal  []string // viendo una plantilla de issue y pudiendo arreglarla: por qué no se usará
	ConfigMal     []string // lo mismo de .editorconfig y de .jighub/ (code_config.go)

	Edit EditAccess // «Editar» y «Eliminar» (code_edicion.go)

	Arbol *ArbolVM     // árbol lateral (code_navegacion.go); nil si no se pudo leer la raíz
	Hist  []priorTouch // toques de esta ruta hasta el @N visto, del más nuevo al más viejo (para la autoría anterior)
	// Analysis son las marcas de los informes de análisis (analisis_page.go); nil si no hay o no se pueden ver.
	Analysis *FileAnalysis
	Formato  formatoVM // los cambios de solo formato que salta la autoría (code_autoria_formato.go)
	Movidas  movidasVM // el código movido que sigue la autoría (code_autoria_movidas.go)
}

const (
	maxViewBytes  = 1 << 20
	hugeHeadBytes = 256 << 10
	maxImageBytes = 10 << 20
	chunkLines    = 100
)

var imageExt = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".avif": "image/avif", ".ico": "image/x-icon", ".svg": "image/svg+xml", ".bmp": "image/bmp",
}

func (s *Server) codeFile(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx, ref, cr, ok := s.codeRefOf(w, r, ref, r.PathValue("path"))
	if !ok {
		return
	}
	tx, hasRef, rel := cr.Tx, cr.HasRef, cr.Rest
	rel, err := cleanPath(rel)
	if err != nil || rel == "" {
		s.notFound(w, r)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "codigo", "Código")
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	rf, ok := s.resolveRef(w, r, *pg.Status, tx, hasRef)
	if !ok {
		return
	}
	l := codeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: rf.Tx, AtTip: rf.AtTip}
	p := ref.Project
	info, err := s.catMemo(ctx, p, rf.Tx, rel)
	if err != nil {
		if jigd.IsNotFound(err) {
			s.lostPath(ctx, w, r, p, l, rf.Tx, rel, false) // ruta_perdida.go
			return
		}
		s.jigdFail(w, r, err)
		return
	}
	if info.Kind == "dir" {
		http.Redirect(w, r, l.Tree(rel), http.StatusSeeOther)
		return
	}
	vm := FileVM{Page: pg, Ref: rf, L: l, Path: rel, Name: path.Base(rel), Info: info, Size: info.Size, Perma: l.PermaFile(rel)}
	vm.Copias = copiasDe(s.cfg.BaseURL, strings.TrimPrefix(ref.Base(), "/"), l, rel, false)
	vm.Parent = path.Dir(rel)
	if vm.Parent == "." {
		vm.Parent = ""
	}
	vm.Title = vm.Name + " · " + p.Name
	vm.Crumbs = append(vm.Crumbs, s.pathCrumbs(l, rel, false)...)
	vm.Source = r.URL.Query().Get("fuente") == "1"
	vm.Formato.Off = r.URL.Query().Get("formato") == "ver"
	vm.Movidas.Off = r.URL.Query().Get("movidas") == "ver"
	vm.Tries, _ = strconv.Atoi(r.URL.Query().Get("intento"))
	vm.V.Pagina, _ = strconv.Atoi(r.URL.Query().Get("pagina"))
	vm.V.Query = tableQueryOf(r.URL.Query())
	vm.V.Angle = r.URL.Query().Get("angulo")
	vm.Part, _ = strconv.Atoi(r.URL.Query().Get("parte"))
	if r.URL.Query().Get("linea") != "" && s.jumpToLine(w, r, &vm, p, rel) {
		return
	}
	// La tabla y el cuaderno pesan muchas veces lo que el archivo: se aparta antes de leerlo y se suelta con la página enviada.
	if n := fileViewMemory(rel, info, vm.Source); n > 0 {
		held, release, err := tope.Heavy.Reserve(ctx, n)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		defer release()
		ctx = held
	}
	s.fillFile(ctx, &vm, p, rel)
	if vm.Kind == KindText && s.pool != nil {
		vm.Talks = ref.Base() + "/hablan/" + refSeg(ref.Trunk, rf.Tx) + "/" + escPath(rel)
	}
	vm.Licencia = s.resumenDeLicencia(ctx, p, rf.Tx, rel, info.Hash)
	vm.Zone = s.badgeZones(ctx, p, []string{rel}).Note(rel)
	vm.Owners = s.fileOwners(ctx, ref.Org, p, rf.Tx, rel)
	if rel == "CODEOWNERS" && u != nil && s.can(ctx, u, authz.ProjectLand, ref) {
		vm.OwnersIssues = s.ownersIssues(ctx, ref.Org, p, rf.Tx)
	}
	if strings.HasPrefix(rel, ".jighub/ISSUE_TEMPLATE/") && u != nil && s.can(ctx, u, authz.ProjectLand, ref) {
		vm.PlantillaMal = s.templateProblems(ctx, p, rf.Tx, rel)
	}
	if reviewableConfig(rel) && u != nil && s.can(ctx, u, authz.ProjectLand, ref) {
		tip := uint64(0)
		if rf.AtTip {
			tip = rf.Tx
		}
		vm.ConfigMal = s.configProblems(ctx, p, rf.Tx, tip, rel)
	}
	vm.Edit = s.editAccess(ctx, ref, u, rf, rel, vm.Kind, false)
	vm.Arbol = s.arbolFor(ctx, p, l, rel, true)
	vm.Analysis = s.fileAnalysis(ctx, ref, u, rf.Tx, rel, info.Hash, vm.First+len(vm.Lines))
	if r.Header.Get("HX-Request") == "true" && r.URL.Query().Get("parcial") == "1" {
		s.render(w, r, http.StatusOK, fileBody(vm))
		return
	}
	if ref.Trunk == "" {
		vm.Meta = s.metaFile(ref, u, rel, rf.Tx, r)
	}
	s.render(w, r, http.StatusOK, filePage(vm))
}

// fillFile lee el contenido del archivo y arma lo que la vista necesita según su tipo.
func (s *Server) fillFile(ctx context.Context, vm *FileVM, p store.Project, rel string) {
	info := vm.Info
	if info.Kind == "symlink" || info.Kind == "link" || info.Target != "" {
		vm.Kind, vm.Target, vm.BState = KindLink, info.Target, BlameNone
		if to := path.Join(path.Dir(rel), info.Target); to != "." && !path.IsAbs(info.Target) && to != ".." && !strings.HasPrefix(to, "../") {
			vm.TargetHref = vm.L.File(to) // solo si el destino cae dentro del proyecto
		}
		return
	}
	if s.fillVisor(ctx, vm, p, rel) {
		return
	}
	var data []byte
	if paged(info.Size) && s.fillPart(ctx, vm, p, rel) {
		return
	}
	if info.Size > maxViewBytes {
		b, _, err := s.jd.ReadHead(ctx, p.JigdProject, vm.Ref.Tx, rel, hugeHeadBytes)
		if err != nil {
			vm.Kind, vm.BState = KindBinary, BlameNone
			return
		}
		data = b
		vm.Kind = KindHuge
	} else {
		b, _, err := s.readMemo(ctx, p, vm.Ref.Tx, rel, maxViewBytes, info.Hash, info.Size)
		if err != nil {
			vm.Kind, vm.BState = KindBinary, BlameNone
			return
		}
		data = b
	}
	hash := info.Hash
	if conv, enc := decodeText(data, vm.Kind == KindHuge); enc != "" {
		data, vm.Encoding, hash = conv, enc, info.Hash+":utf8"
	} else if vm.Kind == KindHuge {
		data = wholeRunes(data) // el corte puede partir un carácter: se descarta lo que quede a medias
	}
	if !utf8.Valid(data) || strings.IndexByte(string(data[:min(len(data), 8192)]), 0) >= 0 {
		vm.Kind, vm.BState = KindBinary, BlameNone
		s.fillAuthor(ctx, vm, p)
		return
	}
	s.fillAuthor(ctx, vm, p)
	if vm.Kind != KindHuge {
		vm.Kind = KindText
	}
	vm.LFSSize, vm.LFS = lfsSize(data)
	vm.Ocultos = ocultos.Find(data)
	// Un MiB de saltos de línea son un millón de filas de HTML: se pintan las primeras, como las de un archivo enorme.
	if cut := lineCut(data, maxViewLines+1); cut < len(data) {
		data, vm.Kind = data[:cut], KindHuge
	}
	hl := s.highlighted(ctx, hash, rel, data)
	vm.Lines, vm.Lang = hl.Lines, hl.Lang
	// el índice de símbolos se hizo con los bytes originales
	if symbols.LangOf(rel) != "" && !hl.Plain && vm.Encoding == "" {
		vm.Syms = true
		vm.Lines = s.linkModules(ctx, p, vm, data, s.linkSymbols(ctx, p, vm, data, hl.Lines))
	}
	vm.NLines = len(hl.Lines)
	if vm.Kind == KindHuge {
		// del texto cortado se muestran las líneas completas; la última, la que quedó a medias, se omite
		if n := len(vm.Lines); n > 1 {
			vm.Lines = vm.Lines[:n-1]
		}
		vm.Shown = len(vm.Lines)
		vm.NLines = vm.Shown
	}
	vm.Lines = ocultos.MarkLines(vm.Lines)
	vm.Cols = maxCols(data)
	vm.Chunks = (len(vm.Lines) + chunkLines - 1) / chunkLines
	if vm.Kind == KindText && (isMarkdown(rel) || isMarkup(rel)) && !vm.Source {
		l := vm.L
		key := fmt.Sprintf("mdfile:%s:%s:%s", highlight.ClassPrefix, scopeKey(ctx, p), info.Hash+":"+strconv.FormatUint(vm.Ref.Tx, 10)+":"+rel) + visitorKey(ctx)
		v, err := memo(s.cache, key, forever, func() (readmeOut, error) {
			dir := path.Dir(rel)
			if dir == "." {
				dir = ""
			}
			doc := data
			if convert := marcado.Converter(rel); convert != nil {
				doc = convert(data)
			}
			_, release, err := tope.Heavy.Reserve(ctx, readmeMemory(doc))
			if err != nil {
				return readmeOut{}, err
			}
			defer release()
			out, err := md.RenderReadme(doc, md.HTMLOptions{
				Ctx:      ctx,
				Dir:      dir,
				FileBase: l.fileBase(vm.Ref.Tx),
				RawBase:  l.rawBase(vm.Ref.Tx),
				Full:     l.rawBase(vm.Ref.Tx) + "/" + escPath(rel),

				FrontMatter: !isMarkup(rel),
			})
			return readmeResult(out, err)
		})
		vm.Waiting = err == nil && md.Waiting(v.HTML)
		if err == nil && v.HTML != "" && !v.Text { // con solo el texto, mejor la vista del código
			vm.Kind, vm.Rendered = KindMarkdown, md.CopyButtons(v.HTML)
			vm.Index = fileOutline(vm.Rendered)
			vm.BState = BlameNone
			return
		}
	}
	if vm.Kind == KindHuge {
		vm.BState = BlameNone
		vm.BNote = "El archivo es muy grande para calcular la autoría por línea."
		return
	}
	if vm.Encoding != "" { // las líneas de la autoría se cuentan sobre los bytes originales
		vm.BState = BlameNone
		return
	}
	s.fillBlame(ctx, vm, p, rel, data)
}

// maxViewLines es cuántas líneas pinta la vista de archivo.
const maxViewLines = 50_000

// lineCut es el largo de las primeras n líneas de data, con sus saltos.
func lineCut(data []byte, n int) int {
	at := 0
	for ; n > 0; n-- {
		i := bytes.IndexByte(data[at:], '\n')
		if i < 0 {
			return len(data)
		}
		at += i + 1
	}
	return at
}

// maxCols devuelve el ancho en columnas de la línea más larga (tabuladores a 4), con tope.
func maxCols(data []byte) int {
	best, cur := 0, 0
	for _, b := range data {
		switch b {
		case '\n':
			if cur > best {
				best = cur
			}
			cur = 0
		case '\t':
			cur += 4
		default:
			if b&0xC0 != 0x80 { // los bytes de continuación UTF-8 no son columnas
				cur++
			}
		}
	}
	if cur > best {
		best = cur
	}
	return best
}

// highlighted resalta el texto una sola vez por contenido (hash) y nombre.
func (s *Server) highlighted(ctx context.Context, hash, rel string, data []byte) highlight.Result {
	key := "hl:" + highlight.ClassPrefix + ":" + hash + ":" + path.Base(rel)
	res, _ := memo(s.cache, key, forever, func() (highlight.Result, error) {
		return highlight.Lines(ctx, path.Base(rel), data), nil
	})
	return res
}

// fillAuthor busca quién escribió esta versión del archivo (el último @N ≤ el que se mira que lo tocó).
func (s *Server) fillAuthor(ctx context.Context, vm *FileVM, p store.Project) {
	if vm.L.Trunk != "" {
		s.fillAuthorTrunk(ctx, vm, p)
		return
	}
	if !s.ensurePaths(ctx, p, vm.Ref.Tx) {
		vm.AuthorPending = true
		return
	}
	lt, err := s.q.LatestTouch(ctx, store.LatestTouchParams{ProjectID: p.ID, Path: vm.Path, Tx: int64(vm.Ref.Tx)})
	if err != nil {
		return
	}
	vm.Version = uint64(lt.Tx)
	recs, err := s.records(ctx, p, []int64{lt.Tx})
	if err == nil {
		if rec, ok := recs[lt.Tx]; ok {
			vm.Author = &LastChange{Tx: uint64(lt.Tx), Agent: rec.Agent, Motive: rec.Motive, At: rec.LandedAt.Time}
			s.titleMotives(ctx, p.ID, &vm.Author.Motive)
		}
	}
	h, err := s.q.FileHistory(ctx, store.FileHistoryParams{ProjectID: p.ID, Path: vm.Path, Tx: int64(vm.Ref.Tx), Limit: maxHistArchivo})
	if err == nil {
		vm.Touches = len(h)
		vm.Hist = make([]priorTouch, len(h))
		for i, t := range h {
			vm.Hist[i] = priorTouch{Tx: uint64(t.Tx), Op: t.Op}
		}
	}
}

// La primera vez de una versión, jig tarda unos cientos de milisegundos en la autoría: la página la espera blameWait y, si no
// llegó, sale sin ella; el sondeo (parcial) espera hasta blameWaitPoll y responde en cuanto está.
const (
	blameWait     = 80 * time.Millisecond
	blameWaitPoll = 5 * time.Second
)

// fillBlame obtiene la autoría por línea de la versión: de la caché de PostgreSQL, o la calcula en segundo plano con River
// (y, sin cola, en la misma petición). Mientras no esté, la página sale sin la columna y se sondea sola.
func (s *Server) fillBlame(ctx context.Context, vm *FileVM, p store.Project, rel string, data []byte) {
	if vm.L.Trunk != "" {
		s.fillBlameTrunk(ctx, vm, p, rel, data)
		return
	}
	if vm.Version == 0 {
		vm.BNote = "El índice de rutas todavía no llega a este @N; la autoría aparece en unos segundos."
		vm.waiting()
		return
	}
	if vm.NLines == 1 && vm.Lines[0] == "" {
		vm.BState = BlameNone // archivo vacío: no hay líneas que atribuir
		return
	}
	if vm.NLines > blame.MaxLines {
		vm.BState, vm.BNote = BlameNone, "El archivo tiene más de "+strconv.Itoa(blame.MaxLines)+" líneas: no se calcula la autoría por línea."
		return
	}
	svc := &blame.Service{Q: s.q, JD: s.jd}
	res, ok, err := svc.Cached(ctx, p, rel, vm.Version)
	if err != nil {
		vm.BState, vm.BNote = BlameFailed, "No pudimos leer la autoría guardada."
		return
	}
	if !ok {
		if s.jobs != nil {
			if err := s.enqueueBlame(ctx, p, rel, vm.Version); err != nil {
				vm.BState, vm.BNote = BlameFailed, "No pudimos encolar el cálculo de la autoría."
				return
			}
			wait := blameWait
			if vm.Tries > 0 {
				wait = blameWaitPoll
			}
			deadline := time.Now().Add(wait)
			for time.Now().Before(deadline) && !ok {
				select {
				case <-ctx.Done():
					return
				case <-time.After(20 * time.Millisecond):
				}
				res, ok, _ = svc.Cached(ctx, p, rel, vm.Version)
			}
		} else {
			r, err := s.computeBlame(ctx, svc, p, rel, vm.Version)
			if err != nil {
				vm.BState, vm.BNote = blameFailure(err)
				return
			}
			res, ok = r, true
		}
	}
	if !ok {
		vm.waiting()
		return
	}
	if len(res.LineTx) != len(vm.Lines) {
		// el archivo cambió de forma que la caché ya no describe: se descarta y se vuelve a calcular
		vm.BState, vm.BNote = BlameFailed, "La autoría guardada no coincide con el archivo; se recalcula."
		return
	}
	var skipped []uint64
	if sk, ok := s.skipFormat(ctx, vm, p, rel, data, vm.Version, res.LineTx, res.RenamedFrom); ok {
		res.LineTx, skipped = sk.LineTx, sk.Skipped
	}
	var moved []histlineas.Origin
	if mv, ok := s.followLines(ctx, vm, p, rel, data, vm.Version, res.LineTx, res.RenamedFrom); ok {
		res.LineTx, moved = mv.LineTx, mv.From
	}
	vm.attachBlame(s, ctx, p, res, skipped, moved)
}

func blameFailure(err error) (BlameState, string) {
	if errors.Is(err, blame.ErrNotComputable) {
		return BlameNone, "Este archivo no admite autoría por línea."
	}
	return BlameFailed, "No pudimos calcular quién escribió cada línea. " + jigd.Plain(err)
}

// waiting deja la página sondeando la autoría; tras unos 30 intentos deja de insistir y lo dice.
func (vm *FileVM) waiting() {
	if vm.Tries >= 30 {
		vm.BState, vm.BPoll = BlameFailed, ""
		vm.BNote = "La autoría tarda más de lo normal. Recarga la página para volver a intentarlo."
		return
	}
	vm.BState, vm.BPoll = BlameWaiting, vm.pollURL()
}

func (vm *FileVM) pollURL() string {
	q := url.Values{"parcial": {"1"}, "intento": {strconv.Itoa(vm.Tries + 1)}}
	if vm.Source {
		q.Set("fuente", "1")
	}
	if vm.Formato.Off {
		q.Set("formato", "ver")
	}
	if vm.Movidas.Off {
		q.Set("movidas", "ver")
	}
	return vm.L.File(vm.Path) + "?" + q.Encode()
}

// computeBlame calcula la autoría en la misma petición cuando no hay cola (pruebas, instalaciones sin River); una sola vez
// por versión aunque lleguen varias peticiones a la vez.
func (s *Server) computeBlame(ctx context.Context, svc *blame.Service, p store.Project, rel string, vtx uint64) (blame.Result, error) {
	key := fmt.Sprintf("blame-inline:%s:%d:%s", jigKey(p), vtx, rel)
	v, err, _ := s.cache.sf.Do(key, func() (any, error) {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		return svc.Compute(cctx, p, rel, vtx)
	})
	if err != nil {
		return blame.Result{}, err
	}
	return v.(blame.Result), nil
}

// attachBlame convierte la autoría por línea en filas de columna: agrupa líneas consecutivas del mismo cambio.
func (vm *FileVM) attachBlame(s *Server, ctx context.Context, p store.Project, res blame.Result, skipped []uint64, moved []histlineas.Origin) {
	seen := map[int64]bool{}
	var txs []int64
	for _, tx := range res.LineTx {
		if !seen[int64(tx)] {
			seen[int64(tx)] = true
			txs = append(txs, int64(tx))
		}
	}
	recs, err := s.records(ctx, p, txs)
	if err != nil {
		vm.BState, vm.BNote = BlameFailed, "No pudimos leer los cambios que escribieron el archivo."
		return
	}
	lines := make([]BlameLine, len(res.LineTx))
	for i, tx := range res.LineTx {
		rec := recs[int64(tx)]
		// toda línea lleva los datos de su cambio: la columna los repite al empezar cada trozo de 100 líneas
		lines[i] = BlameLine{Tx: tx, Agent: rec.Agent, Motive: rec.Motive, At: rec.LandedAt.Time, Href: txHref(vm.L.Base, tx)}
		if i < len(skipped) {
			lines[i].Skipped = skipped[i]
		}
		if i < len(moved) && moved[i].By > 0 {
			lines[i].MovedBy, lines[i].MovedFrom, lines[i].MovedLine = moved[i].By, moved[i].Path, moved[i].Line
		}
	}
	s.titleMotives(ctx, p.ID, motiveFields(lines, blameMotive)...)
	vm.setBlame(lines, res)
}

// sameBlock dice si dos líneas van en el mismo bloque de la columna: mismo cambio y, si se saltó uno, el mismo.
func sameBlock(a, b BlameLine) bool {
	return a.Tx == b.Tx && a.Skipped == b.Skipped && a.MovedBy == b.MovedBy && a.MovedFrom == b.MovedFrom
}

// setBlame agrupa líneas consecutivas del mismo cambio (Head y Count), deja la autoría lista en la página y avisa de lo que jig
// recortó o de los renombres por los que pasó el archivo.
func (vm *FileVM) setBlame(lines []BlameLine, res blame.Result) {
	for i := range lines {
		lines[i].Head = i == 0 || !sameBlock(lines[i-1], lines[i])
	}
	for i := 0; i < len(lines); {
		j := i
		for j < len(lines) && sameBlock(lines[j], lines[i]) {
			j++
		}
		lines[i].Count = j - i
		i = j
	}
	vm.Blame, vm.BState = lines, BlameReady
	byAgent := map[string]int{}
	for _, l := range lines {
		byAgent[l.Agent]++
	}
	vm.Shares = autoria.LineShares(byAgent)
	if res.Truncated {
		vm.BNote = "La historia del archivo es muy larga: las líneas más viejas se atribuyen al cambio más antiguo que se recorrió."
	}
	if len(res.RenamedFrom) > 0 {
		vm.BNote = strings.TrimSpace(vm.BNote + " La autoría sigue al archivo por sus renombres: antes se llamó «" + strings.Join(res.RenamedFrom, "», «") + "».")
	}
	vm.fillPrior(res)
}

// ---------- crudo ----------

// codeRaw entrega el contenido de un archivo tal cual (ETag = hash del contenido). En un proyecto público se guarda un año si
// lleva @N y se revalida si es la punta; en los demás no se guarda.
func (s *Server) codeRaw(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx, ref, cr, ok := s.codeRefOf(w, r, ref, r.PathValue("path"))
	if !ok {
		return
	}
	tx, hasRef, rel := cr.Tx, cr.HasRef, cr.Rest
	rel, err := cleanPath(rel)
	if err != nil || rel == "" {
		s.notFound(w, r)
		return
	}
	if !hasRef {
		pg, err := s.projectPage(ctx, ref, u, "codigo", "Código")
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		tx = pg.Status.Tip
	}
	f, info, release, err := s.openRaw(ctx, r, ref.Project, tx, rel, true)
	if err != nil {
		if jigd.IsNotFound(err) || errors.Is(err, os.ErrNotExist) {
			if !s.lostRaw(ctx, w, r, ref, u, tx, rel) { // ruta_perdida.go
				s.notFound(w, r)
			}
			return
		}
		if r.Context().Err() == nil {
			s.jigdFail(w, r, err)
		}
		return
	}
	defer release()
	defer f.Close()
	cache := "private, no-cache" // la punta
	if hasRef {
		cache = cacheInmutable
	}
	if r.URL.Query().Get("suma") == "sha256" {
		line, err := lineaDeSuma(f, path.Base(rel))
		if err != nil {
			if r.Context().Err() == nil {
				s.jigdFail(w, r, err)
			}
			return
		}
		enviaSuma(w, r, info.Hash, cacheSoloPublico(ref.Project, cache), line)
		return
	}
	h := w.Header()
	h.Set("ETag", `"`+info.Hash+`"`)
	if info.Size > jigd.StreamChunk {
		cache = "no-store" // llega por trozos: si se corta a medias, que nadie lo haya guardado
	}
	h.Set("Cache-Control", cacheSoloPublico(ref.Project, cache))
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Disposition", "inline") // además, pone el plazo que se renueva (guardWriter)
	name := path.Base(rel)
	ext := strings.ToLower(path.Ext(name))
	if ct, ok := imageExt[ext]; ok {
		h.Set("Content-Type", ct)
	} else if ct, _, ok := mediaType(name); ok {
		h.Set("Content-Type", ct)
	} else {
		head := make([]byte, 8192)
		n, _ := io.ReadFull(f, head)
		_, _ = f.Seek(0, 0)
		sample := head[:n]
		if n == len(head) {
			sample = wholeRunes(sample) // la muestra puede acabar a medias de un carácter
		}
		if utf8.Valid(sample) && bytes.IndexByte(sample, 0) < 0 {
			h.Set("Content-Type", "text/plain; charset=utf-8")
		} else {
			h.Set("Content-Type", "application/octet-stream")
			h.Set("Content-Disposition", `attachment; filename*=UTF-8''`+url.PathEscape(name))
		}
	}
	if r.URL.Query().Get("descargar") == "1" {
		h.Set("Content-Disposition", `attachment; filename*=UTF-8''`+url.PathEscape(name))
	}
	serveRaw(w, r, name, f)
}
