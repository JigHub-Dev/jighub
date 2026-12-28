package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/authz"
	"jighub/internal/blame"
	"jighub/internal/db"
	"jighub/internal/highlight"
	"jighub/internal/histlineas"
	"jighub/internal/idioma"
	"jighub/internal/index"
	"jighub/internal/jigd"
	"jighub/internal/marcado"
	"jighub/internal/md"
	"jighub/internal/mensaje"
	"jighub/internal/ocultos"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Código: explorador de carpetas y vista de archivo en cualquier @N. Las rutas aceptan un primer segmento `@N`
// (`/arbol/@35/src`, `/archivo/@35/src/a.go`) que fija el estado del tronco que se mira; sin él se mira la punta.
// Un @N es inmutable, así que todo lo que cuelga de él (árbol, README, texto resaltado, autoría) se guarda sin vencer.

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

// resolveRef valida el @N pedido contra la punta. Devuelve false si ya respondió con un error.
func (s *Server) resolveRef(w http.ResponseWriter, r *http.Request, st vbase.Status, tx uint64, hasRef bool) (vbase.RefInfo, bool) {
	if !hasRef {
		return vbase.RefInfo{Tx: st.Tip, Tip: st.Tip, AtTip: true}, true
	}
	if tx > st.Tip {
		s.fail(w, r, http.StatusNotFound, textos.CodigoVerPuntoFuturo.T(r.Context(), tx), textos.CodigoVerTroncoVaElige.T(r.Context(), st.Tip, st.Tip))
		return vbase.RefInfo{}, false
	}
	return vbase.RefInfo{Tx: tx, Tip: st.Tip}, true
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
	if errors.Is(s.refresh(ctx, p), errIndexBehind) { // ya esperó lo suyo: las rutas van detrás del tronco
		return upToDate()
	}
	key := "paths:" + s.llave(ctx, p)
	if _, err := memo(s.cache, key, time.Second, func() (struct{}, error) {
		return struct{}{}, s.catching.wait(ctx, key, pagePatience, refreshBudget, func(wctx context.Context) error {
			_, _, err := index.RefreshPaths(wctx, s.q, s.jd, p, 80)
			return err
		})
	}); err != nil && !errors.Is(err, errIndexBehind) && !errors.Is(err, context.DeadlineExceeded) && !errors.Is(err, context.Canceled) {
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

func (s *Server) codeDir(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	s.codeList(w, r, ref, u, r.PathValue("path"), false)
}

// codeList pinta una carpeta. Con home es `/{org}/{proj}/` de un proyecto sin README, que muestra la raíz como portada.
func (s *Server) codeList(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, raw string, home bool) {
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
	pg, err := s.projectPage(ctx, ref, u, "codigo", textos.ComunCodigo.T(ctx))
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
			here := vbase.CodeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: rf.Tx, AtTip: rf.AtTip}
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
	l := vbase.CodeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: rf.Tx, AtTip: rf.AtTip}
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	if home { // sin README esta es la portada del proyecto: recibe el aviso de s.finish, como la otra (inicio.go)
		if kind, text := s.avisoTake(w, r); text != "" {
			pg.Flash, pg.FlashKind = text, kind
		}
	}
	vm := vcodigo.CodeVM{Page: pg, Ref: rf, L: l, Path: rel, Perma: l.PermaTree(rel)}
	vm.Copias = copiasDe(s.cfg.BaseURL, strings.TrimPrefix(ref.Base(), "/"), l, rel, true)
	// Lo que la carpeta pregunta a la base y no depende entre sí, en una ida.
	var indice store.TrunkIndexState
	var sinIndice error
	_ = db.Juntas(ctx,
		func(ctx context.Context) error { vm.Clone = s.cloneWithoutAccount(ctx, ref); return nil },
		func(ctx context.Context) error { vm.Create = s.editAccess(ctx, ref, u, rf, rel, "", true); return nil },
		func(ctx context.Context) error { vm.Health = s.codeHealth(ctx, ref, *pg.Status); return nil },
		func(ctx context.Context) error { indice, sinIndice = s.indexState(ctx, p.ID); return nil },
	)
	vm.Title = textos.CodigoVerCodigoDe.T(ctx, p.Name)
	if rel != "" {
		vm.Title = path.Base(rel) + " · " + p.Name
		vm.Parent = path.Dir(rel)
		if vm.Parent == "." {
			vm.Parent = ""
		}
		vm.Segments = s.pathCrumbs(l, rel, false)
	}
	if sinIndice != nil || uint64(indice.IndexedTip) < rf.Tx { // la historia y la autoría que se abren desde aquí salen del índice del tronco
		_ = s.refresh(ctx, p) // fuera del lote: tiene su turno y espera
	}
	folder := l.Tree(rel)
	if front { // la portada es la raíz: su dirección de carpeta redirige y perdería la página
		folder = ref.Base() + "/"
	}
	from, to, pag := folderBounds(head.Total, r.URL.Query().Get("pagina"), folder)
	shown, err := s.folderSlice(ctx, p, rf.Tx, rel, head, from, to)
	if errors.Is(err, errCarpetaIncompleta) {
		slog.WarnContext(ctx, "carpeta incompleta", "proyecto", p.Slug, "error", err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.CodigoVerCarpetaIncompleta.T(ctx), textos.CodigoVerCarpetaReintenta.T(ctx))
		return
	}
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
		row := vcodigo.EntryRow{Entry: e, Zone: zones.Note(e.Path)}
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
	var social *vbase.SocialVM
	if front {
		root, err := s.treeMemo(ctx, p, rf.Tx, "") // «Acerca de» mira toda la raíz: licencia y lenguajes
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		social = s.socialFor(ctx, ref, u, rf.Tx)
		vm.Title = p.Name
		vm.Front = &vbase.HomeVM{Page: vm.Page, Social: social, Home: s.homeExtra(ctx, ref, u, *pg.Status), Acerca: s.acercaFor(ctx, ref, rf, root),
			Write: s.editAccess(ctx, ref, u, rf, "", "", true).CreateHref, Image: s.ownImageSrc(ctx, ref), Talk: s.homeTalk(r, ref)}
		row, newHref, err := s.docsRow(ctx, ref, u, rf.Tx, root, "", "")
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		if vm.Front.Row = row; row == nil {
			vm.Front.NewPageHref = newHref
		}
	}
	if ref.Trunk == "" { // otro tronco no se indexa en buscadores: sin metadatos es noindex
		cover := ""
		if vm.Front != nil {
			cover = vm.Front.Image
		}
		vm.Meta = s.metaCode(ref, u, rel, rf.Tx, social, cover, r)
	}
	s.render(w, r, http.StatusOK, vcodigo.CodePage(vm))
}

func readmeName(entries []vcodigo.Entry) string {
	for _, want := range append([]string{"readme.md", "readme.markdown", "readme"}, plainReadmeNames...) {
		for _, e := range entries {
			if !e.Dir && !e.Symlink && strings.ToLower(e.Name) == want {
				return e.Name
			}
		}
	}
	return ""
}

// readme renderiza un markdown del proyecto con sus enlaces relativos resueltos en el mismo @N; un README de otro formato de
// texto sale tal cual (code_readme_texto.go).
func (s *Server) readme(ctx context.Context, p store.Project, tx uint64, file, dir string, l vbase.CodeLinks) string {
	key := fmt.Sprintf("md:%s:%s:%d:%s", highlight.ClassPrefix, s.ambito(ctx, p), tx, file) + visitorKey(ctx) + ":" + string(idioma.Actual(ctx)) // el texto lleva avisos en su idioma
	if unsized(ctx) {
		key += ":sin-medidas"
	}
	v, err := memoPainted(ctx, s.cache, key, func() (readmeOut, error) {
		b, _, err := s.jd.ReadFile(ctx, p.JigdProject, tx, file, 512<<10)
		if err != nil {
			return readmeOut{}, err
		}
		asMarkup := vbase.IsMarkup(file) && utf8.Valid(b) && len(b) < 512<<10
		if plainReadme(file) && !asMarkup {
			out, ok := readmeTextIn(ctx, b, len(b) >= 512<<10)
			if !ok {
				return readmeOut{}, errors.New("no es texto") // idioma: no
			}
			return readmeOut{HTML: out}, nil
		}
		if !utf8.Valid(b) {
			return readmeOut{}, errors.New("no es texto") // idioma: no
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
			FileBase: l.FileBase(tx),
			RawBase:  l.RawBase(tx),
			Full:     l.RawBase(tx) + "/" + vbase.EscPath(file),

			FrontMatter: !asMarkup,
		})
		res, err := readmeResult(out, err)
		if err != nil {
			return res, err
		}
		return s.sizedReadme(ctx, p, tx, l.RawBase(tx), res), nil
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
func (s *Server) pathCrumbs(l vbase.CodeLinks, rel string, includeLast bool) []vbase.Crumb {
	var out []vbase.Crumb
	acc := ""
	parts := strings.Split(rel, "/")
	for i, p := range parts {
		acc = path.Join(acc, p)
		c := vbase.Crumb{Label: p}
		if i < len(parts)-1 || includeLast {
			c.Href = l.Tree(acc)
		}
		out = append(out, c)
	}
	return out
}

// ---------- archivo ----------

var imageExt = map[string]string{
	".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".avif": "image/avif", ".ico": "image/x-icon", ".svg": "image/svg+xml", ".bmp": "image/bmp",
}

func (s *Server) codeFile(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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
	pg, err := s.projectPage(ctx, ref, u, "codigo", textos.ComunCodigo.T(ctx))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	rf, ok := s.resolveRef(w, r, *pg.Status, tx, hasRef)
	if !ok {
		return
	}
	l := vbase.CodeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: rf.Tx, AtTip: rf.AtTip}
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
	vm := vbase.FileVM{Habla: ctx, Page: pg, Ref: rf, L: l, Path: rel, Name: path.Base(rel), Info: info, Size: info.Size, Perma: l.PermaFile(rel)}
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
	if err := s.fillFile(ctx, &vm, p, rel); err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if vm.Llanas != nil {
		q := r.URL.Query()
		q.Del("parcial")
		k, _ := strconv.Atoi(q.Get("tramo"))
		q.Del("tramo")
		vm.TramoQuery = q.Encode()
		// Un tramo es lo mismo que la página, con su permiso y su tapado, sin nada de lo que la rodea.
		if k >= 1 && k <= vm.Tramos() && r.Header.Get("HX-Request") == "true" {
			vm.Analysis = s.fileAnalysis(ctx, ref, u, rf.Tx, rel, info.Hash, vm.First+len(vm.Lines))
			s.render(w, r, http.StatusOK, vcodigo.FileTramo(vm, k))
			return
		}
	}
	// ?porque=1 llega con el panel de fuentes abierto (un enlace compartido, o /porque/ pedido sin htmx).
	vm.PorqueAbierto = r.URL.Query().Has("porque")
	if vm.Kind == vbase.KindText && s.pool != nil {
		vm.Talks = ref.Base() + "/hablan/" + vbase.RefSeg(ref.Trunk, rf.Tx) + "/" + vbase.EscPath(rel)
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
	w.Header().Add("Vary", "Cookie") // el árbol va o no según screenCookie
	vm.Arbol = s.arbolFor(ctx, p, l, rel, true, narrowScreen(r))
	if slices.ContainsFunc(vm.Lines, func(line string) bool { return strings.ContainsRune(line, '\t') }) {
		vm.EditorConfig = s.editorConfigs(ctx, p, l, rel)
	}
	vm.Analysis = s.fileAnalysis(ctx, ref, u, rf.Tx, rel, info.Hash, vm.First+len(vm.Lines))
	if r.Header.Get("HX-Request") == "true" && r.URL.Query().Get("parcial") == "1" {
		s.render(w, r, http.StatusOK, vcodigo.FileBody(vm))
		return
	}
	if ref.Trunk == "" {
		vm.Meta = s.metaFile(ref, u, rel, rf.Tx, r)
	}
	s.render(w, r, http.StatusOK, vcodigo.FilePage(vm))
}

// fillFile lee el contenido del archivo y arma lo que la vista necesita según su tipo.
// El error es el de no haber podido leer el contenido: sin él no hay página (no es un binario).
func (s *Server) fillFile(ctx context.Context, vm *vbase.FileVM, p store.Project, rel string) error {
	info := vm.Info
	if info.Kind == "symlink" || info.Kind == "link" || info.Target != "" {
		vm.Kind, vm.Target, vm.BState = vbase.KindLink, info.Target, vbase.BlameNone
		if to := path.Join(path.Dir(rel), info.Target); to != "." && !path.IsAbs(info.Target) && to != ".." && !strings.HasPrefix(to, "../") {
			vm.TargetHref = vm.L.File(to) // solo si el destino cae dentro del proyecto
		}
		return nil
	}
	if s.fillVisor(ctx, vm, p, rel) {
		return nil
	}
	var data []byte
	if paged(info.Size) && s.fillPart(ctx, vm, p, rel) {
		return nil
	}
	if info.Size > vbase.MaxViewBytes {
		b, _, err := s.jd.ReadHead(ctx, p.JigdProject, vm.Ref.Tx, rel, vbase.HugeHeadBytes)
		if err != nil {
			return err
		}
		data = b
		vm.Kind = vbase.KindHuge
	} else {
		b, _, err := s.readMemo(ctx, p, vm.Ref.Tx, rel, vbase.MaxViewBytes, info.Hash, info.Size)
		if err != nil {
			return err
		}
		data = b
	}
	hash := info.Hash
	if conv, enc := decodeText(data, vm.Kind == vbase.KindHuge); enc != "" {
		data, vm.Encoding, hash = conv, enc, info.Hash+":utf8"
	} else if vm.Kind == vbase.KindHuge {
		data = wholeRunes(data) // el corte puede partir un carácter: se descarta lo que quede a medias
	}
	if !utf8.Valid(data) || strings.IndexByte(string(data[:min(len(data), 8192)]), 0) >= 0 {
		vm.Kind, vm.BState = vbase.KindBinary, vbase.BlameNone
		s.fillAuthor(ctx, vm, p)
		return nil
	}
	s.fillAuthor(ctx, vm, p)
	if vm.Kind != vbase.KindHuge {
		vm.Kind = vbase.KindText
	}
	vm.LFSSize, vm.LFS = lfsSize(data)
	vm.Ocultos = ocultos.Find(data)
	// Un MiB de saltos de línea son un millón de filas de HTML: se pintan las primeras, como las de un archivo enorme.
	if cut := lineCut(data, maxViewLines+1); cut < len(data) {
		data, vm.Kind = data[:cut], vbase.KindHuge
	}
	hl := s.highlighted(ctx, hash, rel, data)
	vm.Lines, vm.Lang = hl.Lines, hl.Lang
	// el índice de símbolos se hizo con los bytes originales
	if symbols.LangOf(rel) != "" && !hl.Plain && vm.Encoding == "" {
		vm.Syms = true
		vm.Lines = s.linkModules(ctx, p, vm, data, s.linkSymbols(ctx, p, vm, data, hl.Lines))
	}
	vm.NLines = len(hl.Lines)
	if vm.Kind == vbase.KindHuge {
		// del texto cortado se muestran las líneas completas; la última, la que quedó a medias, se omite
		if n := len(vm.Lines); n > 1 {
			vm.Lines = vm.Lines[:n-1]
		}
		vm.Shown = len(vm.Lines)
		vm.NLines = vm.Shown
	}
	vm.Lines = ocultos.MarkLines(vm.Lines)
	vm.Cols = maxCols(data)
	vm.Chunks = (len(vm.Lines) + vbase.ChunkLines - 1) / vbase.ChunkLines
	if vm.Kind == vbase.KindText && len(vm.Lines) > vbase.LargoDesde {
		vm.Llanas = plainLines(data, len(vm.Lines))
	}
	if vm.Kind == vbase.KindText && (vbase.IsMarkdown(rel) || vbase.IsMarkup(rel)) && !vm.Source {
		l := vm.L
		key := fmt.Sprintf("mdfile:%s:%s:%s", highlight.ClassPrefix, s.ambito(ctx, p), info.Hash+":"+strconv.FormatUint(vm.Ref.Tx, 10)+":"+rel) + visitorKey(ctx)
		v, err := memoPainted(ctx, s.cache, key, func() (readmeOut, error) {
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
				FileBase: l.FileBase(vm.Ref.Tx),
				RawBase:  l.RawBase(vm.Ref.Tx),
				Full:     l.RawBase(vm.Ref.Tx) + "/" + vbase.EscPath(rel),

				FrontMatter: !vbase.IsMarkup(rel),
			})
			res, err := readmeResult(out, err)
			if err != nil {
				return res, err
			}
			return s.sizedReadme(ctx, p, vm.Ref.Tx, l.RawBase(vm.Ref.Tx), res), nil
		})
		vm.Waiting = err == nil && md.Waiting(v.HTML)
		if err == nil && v.HTML != "" && !v.Text { // con solo el texto, mejor la vista del código
			vm.Kind, vm.Rendered = vbase.KindMarkdown, md.CopyButtons(v.HTML)
			vm.Index = fileOutline(vm.Rendered)
			vm.BState = vbase.BlameNone
			return nil
		}
	}
	if vm.Kind == vbase.KindHuge {
		vm.BState = vbase.BlameNone
		vm.BNote = textos.CodigoVerAutoriaGrande.T(ctx)
		return nil
	}
	if vm.Encoding != "" { // las líneas de la autoría se cuentan sobre los bytes originales
		vm.BState = vbase.BlameNone
		return nil
	}
	s.fillBlame(ctx, vm, p, rel, data)
	return nil
}

// plainLines son las n líneas de data sin color, con las mismas marcas de lo que no se ve. nil si no cuadran con las pintadas.
func plainLines(data []byte, n int) []string {
	lines := strings.Split(highlight.Normalize(data), "\n")
	if len(lines) != n {
		return nil
	}
	for i, l := range lines {
		lines[i] = html.EscapeString(l)
	}
	return ocultos.MarkLines(lines)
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
func (s *Server) fillAuthor(ctx context.Context, vm *vbase.FileVM, p store.Project) {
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
			vm.Author = &vbase.LastChange{Tx: uint64(lt.Tx), Agent: rec.Agent, Motive: rec.Motive, At: rec.LandedAt.Time, GitAuthor: mensaje.SinCorreos(rec.GitAuthor)}
			s.titleMotives(ctx, p.ID, &vm.Author.Motive)
			s.signLast(ctx, p.ID, vm.Author)
		}
	}
	h, err := s.q.FileHistory(ctx, store.FileHistoryParams{ProjectID: p.ID, Path: vm.Path, Tx: int64(vm.Ref.Tx), Limit: vbase.MaxHistArchivo})
	if err == nil {
		vm.Touches = len(h)
		vm.Hist = make([]vbase.PriorTouch, len(h))
		for i, t := range h {
			vm.Hist[i] = vbase.PriorTouch{Tx: uint64(t.Tx), Op: t.Op}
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
func (s *Server) fillBlame(ctx context.Context, vm *vbase.FileVM, p store.Project, rel string, data []byte) {
	if vm.L.Trunk != "" {
		s.fillBlameTrunk(ctx, vm, p, rel, data)
		return
	}
	if vm.Version == 0 {
		vm.BNote = textos.CodigoVerAutoriaSinIndice.T(ctx)
		vm.WaitingV()
		return
	}
	if vm.NLines == 1 && vm.Lines[0] == "" {
		vm.BState = vbase.BlameNone // archivo vacío: no hay líneas que atribuir
		return
	}
	if vm.NLines > blame.MaxLines {
		vm.BState, vm.BNote = vbase.BlameNone, textos.CodigoVerAutoriaLineas.T(ctx, blame.MaxLines)
		return
	}
	svc := &blame.Service{Q: s.q, JD: s.jd}
	res, ok, err := svc.Cached(ctx, p, rel, vm.Version)
	if err != nil {
		vm.BState, vm.BNote = vbase.BlameFailed, textos.CodigoVerAutoriaNoLeida.T(ctx)
		return
	}
	if !ok {
		if s.jobs != nil {
			if err := s.enqueueBlame(ctx, p, rel, vm.Version); err != nil {
				vm.BState, vm.BNote = vbase.BlameFailed, textos.CodigoVerAutoriaNoEncolada.T(ctx)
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
				vm.BState, vm.BNote = blameFailureIn(ctx, err)
				return
			}
			res, ok = r, true
		}
	}
	if !ok {
		vm.WaitingV()
		return
	}
	if len(res.LineTx) != len(vm.Lines) {
		// el archivo cambió de forma que la caché ya no describe: se descarta y se vuelve a calcular
		vm.BState, vm.BNote = vbase.BlameFailed, textos.CodigoVerAutoriaDistinta.T(ctx)
		return
	}
	var skipped []uint64
	if sk, ok := s.skipFormat(ctx, vm, p, rel, data, vm.Version, res.LineTx, res.RenamedFrom); ok {
		res.LineTx, skipped = sk.LineTx, sk.Skipped
	}
	recs, err := s.records(ctx, p, distinctTxs(res.LineTx))
	if err != nil {
		vm.BState, vm.BNote = vbase.BlameFailed, textos.CodigoVerAutoriaSinCambios.T(ctx)
		return
	}
	var moved []histlineas.Origin
	if mv, ok := s.followLines(ctx, vm, p, rel, data, vm.Version, res.LineTx, res.RenamedFrom, nil, recs); ok {
		res.LineTx, moved = mv.LineTx, mv.From
	}
	attachBlame(vm, s, ctx, p, res, skipped, moved, recs)
}

// blameFailure es blameFailureIn en español; quien tiene la petición usa blameFailureIn.
func blameFailure(err error) (vbase.BlameState, string) {
	return blameFailureIn(idioma.Con(context.Background(), string(idioma.ES)), err)
}

func blameFailureIn(ctx context.Context, err error) (vbase.BlameState, string) {
	if errors.Is(err, blame.ErrNotComputable) {
		return vbase.BlameNone, textos.CodigoVerAutoriaNoAdmite.T(ctx)
	}
	return vbase.BlameFailed, textos.CodigoVerAutoriaFallo.T(ctx, jigd.Plain(err))
}

// computeBlame calcula la autoría en la misma petición cuando no hay cola (pruebas, instalaciones sin River); una sola vez
// por versión aunque lleguen varias peticiones a la vez.
func (s *Server) computeBlame(ctx context.Context, svc *blame.Service, p store.Project, rel string, vtx uint64) (blame.Result, error) {
	key := fmt.Sprintf("blame-inline:%s:%d:%s", s.llave(ctx, p), vtx, rel)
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

// distinctTxs son los cambios de una autoría, sin repetir.
func distinctTxs(lineTx []uint64) []int64 {
	seen := map[int64]bool{}
	var txs []int64
	for _, tx := range lineTx {
		if !seen[int64(tx)] {
			seen[int64(tx)] = true
			txs = append(txs, int64(tx))
		}
	}
	return txs
}

// attachBlame convierte la autoría por línea en filas de columna: agrupa líneas consecutivas del mismo cambio. recs son las
// fichas ya leídas; las que falten (se llegó a ellas siguiendo código) se piden.
func attachBlame(vm *vbase.FileVM, s *Server, ctx context.Context, p store.Project, res blame.Result, skipped []uint64, moved []histlineas.Origin, recs map[int64]store.TrunkIndex) {
	var missing []int64
	for _, tx := range distinctTxs(res.LineTx) {
		if _, ok := recs[tx]; !ok {
			missing = append(missing, tx)
		}
	}
	more, err := s.records(ctx, p, missing)
	if err != nil {
		vm.BState, vm.BNote = vbase.BlameFailed, textos.CodigoVerAutoriaSinCambios.T(ctx)
		return
	}
	if recs == nil {
		recs = map[int64]store.TrunkIndex{}
	}
	maps.Copy(recs, more)
	lines := make([]vbase.BlameLine, len(res.LineTx))
	for i, tx := range res.LineTx {
		rec := recs[int64(tx)]
		// toda línea lleva los datos de su cambio: la columna los repite al empezar cada trozo de 100 líneas
		lines[i] = vbase.BlameLine{Tx: tx, Agent: rec.Agent, GitAuthor: mensaje.SinCorreos(rec.GitAuthor), Motive: rec.Motive, At: rec.LandedAt.Time, Href: vbase.TxHref(vm.L.Base, tx)}
		if i < len(skipped) {
			lines[i].Skipped = skipped[i]
		}
		if i < len(moved) {
			markOrigin(&lines[i], moved[i])
		}
	}
	s.titleMotives(ctx, p.ID, motiveFields(lines, blameMotive)...)
	s.signBlame(ctx, p.ID, lines)
	vm.SetBlame(lines, res)
}

// ---------- crudo ----------

// codeRaw entrega el contenido de un archivo tal cual (ETag = hash del contenido). En un proyecto público se guarda un año si
// lleva @N y se revalida si es la punta; en los demás no se guarda.
func (s *Server) codeRaw(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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
		pg, err := s.projectPage(ctx, ref, u, "codigo", textos.ComunCodigo.T(ctx))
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
