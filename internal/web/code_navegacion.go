package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Navegación del explorador: carpetas compactadas (`a/b/c/`), árbol lateral que se carga por demanda, enlace a la autoría anterior
// de cada bloque y la insignia de zona protegida. Todo cuelga de un @N inmutable salvo las zonas, que son las de la política vigente.

// treeMemo lista una carpeta de @tx ENTERA y la guarda sin vencer. Para solo enseñarla está folderHead.
func (s *Server) treeMemo(ctx context.Context, p store.Project, tx uint64, rel string) ([]vcodigo.Entry, error) {
	if l, ok := peek[Listing](s.cache, s.tramoKey(ctx, p, tx, 0, rel)); ok && l.Whole() {
		return l.Entries, nil
	}
	return memo(s.cache, s.treeKey(ctx, p, tx, rel), forever, func() ([]vcodigo.Entry, error) {
		return listTree(ctx, s.jd, p.JigdProject, tx, rel)
	})
}

func (s *Server) treeKey(ctx context.Context, p store.Project, tx uint64, rel string) string {
	return fmt.Sprintf("tree:%s:%d:%s", s.ambito(ctx, p), tx, rel)
}

// treeSeen es la lectura de un recorrido del árbol entero: aprovecha lo que treeMemo ya tiene, pero no guarda cada carpeta
// aparte, porque miles de ellas echarían de la memoria todo lo demás; lo que pide va a la lista del @N (arbol_lista.go).
func (s *Server) treeSeen(ctx context.Context, leido *arbolLeido, p store.Project, tx uint64, rel string) ([]vcodigo.Entry, error) {
	if es, ok := peek[[]vcodigo.Entry](s.cache, s.treeKey(ctx, p, tx, rel)); ok {
		return es, nil
	}
	if l, ok := peek[Listing](s.cache, s.tramoKey(ctx, p, tx, 0, rel)); ok && l.Whole() {
		return l.Entries, nil
	}
	if es, ok := leido.carpeta(rel); ok {
		return entradasDe(es), nil
	}
	tr, err := s.jd.Tree(ctx, p.JigdProject, tx, rel)
	if err != nil {
		return nil, errDeArbol(err, rel, tx)
	}
	leido.apunta(rel, tr.Entries)
	return entradasDe(tr.Entries), nil
}

// ---------- carpetas por tramos ----------

// maxTreeLimit es lo más que `tree` de jig da en un tramo.
const maxTreeLimit = 10000

// tramoKey es la clave del tramo de rel que empieza en la posición from (desde 0).
func (s *Server) tramoKey(ctx context.Context, p store.Project, tx uint64, from int, rel string) string {
	return fmt.Sprintf("treep:%s:%d:%d:%s", s.ambito(ctx, p), tx, from, rel)
}

// maxTreeLoad es lo más que dura una lectura de carpeta compartida.
const maxTreeLoad = time.Minute

// treeFlights son las lecturas de carpeta en curso, una por clave. El valor cero vale.
type treeFlights struct {
	mu sync.Mutex
	m  map[string]*treeFlight
}

type treeFlight struct {
	waiters int // peticiones que la esperan, contando la que la carga
	cancel  context.CancelFunc
	done    chan struct{} // se cierra con val y err ya puestos
	val     any
	err     error
}

// join apunta una espera a la lectura de key. Si no hay ninguna la crea: lead dice que a quien llama le toca cargarla, con lctx.
func (g *treeFlights) join(ctx context.Context, key string) (f *treeFlight, lctx context.Context, lead bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if f = g.m[key]; f != nil {
		f.waiters++
		return f, nil, false
	}
	lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), maxTreeLoad)
	f = &treeFlight{waiters: 1, cancel: cancel, done: make(chan struct{})}
	if g.m == nil {
		g.m = map[string]*treeFlight{}
	}
	g.m[key] = f
	return f, lctx, true
}

// leave quita una espera. La última cancela la carga y la saca del mapa en el mismo cerrojo: nadie se engancha a una cancelada.
func (g *treeFlights) leave(key string, f *treeFlight) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if f.waiters--; f.waiters == 0 {
		f.cancel()
		if g.m[key] == f {
			delete(g.m, key)
		}
	}
}

// finish reparte el resultado a quienes esperan.
func (g *treeFlights) finish(key string, f *treeFlight, val any, err error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	f.val, f.err = val, err
	if g.m[key] == f {
		delete(g.m, key)
	}
	close(f.done)
	f.cancel()
}

// treeShared es memo para las lecturas por tramos. La carga la comparten varias peticiones y la hace la primera en su propia
// goroutine, así que ocupa sitio en los topes de esa petición; se cancela cuando ya no la espera ninguna.
func treeShared[T any](ctx context.Context, c *cache, key string, load func(context.Context) (T, error)) (T, error) {
	var zero T
	if v, ok := peek[T](c, key); ok {
		return v, nil
	}
	c.mu.Lock()
	ep := c.epoch
	c.mu.Unlock()
	flight := key + "#" + strconv.FormatUint(ep, 10) // como en memo: tras un drop no se une a una carga anterior
	f, lctx, lead := c.tree.join(ctx, flight)
	stop := context.AfterFunc(ctx, func() { c.tree.leave(flight, f) })
	defer func() {
		if stop() {
			c.tree.leave(flight, f)
		}
	}()
	if !lead {
		select {
		case <-f.done:
		case <-ctx.Done():
			return zero, ctx.Err()
		}
		if f.err != nil {
			return zero, f.err
		}
		return f.val.(T), nil
	}
	val, err := zero, errors.New("la lectura de la carpeta se cortó") // lo que reciben los demás si load entra en pánico // idioma: no
	defer func() { c.tree.finish(flight, f, val, err) }()
	val, err = load(lctx)
	if err == nil {
		size := sizeOf(key, val)
		c.mu.Lock()
		if ep == c.epoch {
			c.store(key, val, size, forever)
		}
		c.mu.Unlock()
	}
	return val, err
}

// folderHead lee una carpeta para enseñarla: entera si cabe en un tramo (o si jig no sabe de tramos) y, si no, sus primeras
// folderPageSize entradas por nombre con el total. El explorador, la compactación y el árbol lateral comparten la lectura.
func (s *Server) folderHead(ctx context.Context, p store.Project, tx uint64, rel string) (Listing, error) {
	// Una lista entera mayor que un tramo no vale aquí: el orden de ?pagina= cambiaría según lo que hubiera en memoria.
	if es, ok := peek[[]vcodigo.Entry](s.cache, s.treeKey(ctx, p, tx, rel)); ok && len(es) <= folderPageSize {
		return Listing{Entries: es, Total: len(es)}, nil
	}
	return treeShared(ctx, s.cache, s.tramoKey(ctx, p, tx, 0, rel), func(ctx context.Context) (Listing, error) {
		return listTramo(ctx, s.jd, p.JigdProject, tx, rel, folderPageSize, "")
	})
}

// errCarpetaIncompleta es una carpeta por tramos cuya lista jig dejó a medias.
var errCarpetaIncompleta = errors.New("la lectura de la carpeta quedó incompleta") // idioma: no

// folderSlice da las entradas [from, to) de la carpeta que empieza en head (folderBounds: from es múltiplo de folderPageSize).
// En una carpeta por tramos, jig solo sabe seguir desde un nombre: lo que queda antes de from se salta de maxTreeLimit en
// maxTreeLimit.
func (s *Server) folderSlice(ctx context.Context, p store.Project, tx uint64, rel string, head Listing, from, to int) ([]vcodigo.Entry, error) {
	if head.Whole() {
		return head.Entries[from:to], nil
	}
	if from == 0 {
		return head.Entries, nil
	}
	l, err := treeShared(ctx, s.cache, s.tramoKey(ctx, p, tx, from, rel), func(ctx context.Context) (Listing, error) {
		after := head.Next
		for skip := from - len(head.Entries); skip > 0; {
			l, err := listTramo(ctx, s.jd, p.JigdProject, tx, rel, min(skip, maxTreeLimit), after)
			if err != nil {
				return Listing{}, err
			}
			// Sin entradas o con el mismo cursor no se avanza: seguir pidiendo sería repetir hasta el plazo.
			if l.Next == "" || len(l.Entries) == 0 || l.Next == after {
				return Listing{}, fmt.Errorf("%w: %s en @%d", errCarpetaIncompleta, rel, tx) // idioma: no
			}
			skip -= len(l.Entries)
			after = l.Next
		}
		return listTramo(ctx, s.jd, p.JigdProject, tx, rel, to-from, after)
	})
	return l.Entries, err
}

// readmeAfter son los nombres justo anteriores, por bytes, a las formas corrientes de escribir «readme».
var readmeAfter = []string{"READMD", "ReadMd", "Readmd", "readmd"}

// folderReadme es el nombre del README de la carpeta que empieza en head, o "". En una carpeta por tramos puede no estar en el
// primero: se piden a jig los nombres que siguen a cada forma de escribirlo.
func (s *Server) folderReadme(ctx context.Context, p store.Project, tx uint64, rel string, head Listing) (string, error) {
	if head.Whole() {
		return readmeName(head.Entries), nil
	}
	return treeShared(ctx, s.cache, fmt.Sprintf("tree-readme:%s:%d:%s", s.ambito(ctx, p), tx, rel), func(ctx context.Context) (string, error) {
		var found []vcodigo.Entry
		for _, after := range readmeAfter {
			l, err := listTramo(ctx, s.jd, p.JigdProject, tx, rel, 32, after)
			if err != nil {
				return "", err
			}
			found = append(found, l.Entries...)
		}
		return readmeName(found), nil
	})
}

// ---------- carpetas compactadas ----------

const (
	maxCadena    = 6  // tramos de una cadena `a/b/c/` (el primero incluido)
	maxCompactar = 60 // carpetas de un listado que se miran para compactar
)

// compactChain sigue a first mientras cada carpeta contenga solo otra carpeta, hasta tope tramos. Devuelve la cadena con first
// delante; una carpeta que no compacta da una cadena de un tramo. list lee una carpeta; si falla, la cadena termina ahí.
func compactChain(first vcodigo.Entry, list func(dir vcodigo.Entry) ([]vcodigo.Entry, error), tope int) []vcodigo.Entry {
	chain := []vcodigo.Entry{first}
	cur := first
	for len(chain) < tope {
		kids, err := list(cur)
		if err != nil || len(kids) != 1 || !kids[0].Dir {
			break
		}
		cur = kids[0]
		chain = append(chain, cur)
	}
	return chain
}

// unchangedSince es el @N más viejo en el que la carpeta dir de @tx ya era como en @tx: el de su último cambio. Leerla ahí
// aprovecha lo ya leído: con un land por minuto, cada vista de la raíz volvía a pedir a jig decenas de carpetas que nadie tocó.
// Solo en principal; los @N de un tronco de versión no cuentan igual.
func unchangedSince(ctx context.Context, tx uint64, dir vcodigo.Entry) uint64 {
	if jigd.TrunkOf(ctx) == "" && dir.LastTx > 0 && dir.LastTx < tx {
		return dir.LastTx
	}
	return tx
}

// compactRows da, por la ruta de cada carpeta de entries que compacta, su cadena. Una carpeta sin archivos debajo no se mira
// (`files` es 0). Las lecturas van en paralelo, comparten caché con el explorador y, si tardan, la fila queda sin compactar.
func (s *Server) compactRows(ctx context.Context, p store.Project, tx uint64, entries []vcodigo.Entry) map[string][]vcodigo.Entry {
	var dirs []vcodigo.Entry
	for _, e := range entries {
		if e.Dir && e.Files > 0 && len(dirs) < maxCompactar {
			dirs = append(dirs, e)
		}
	}
	if len(dirs) == 0 {
		return nil
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	list := func(dir vcodigo.Entry) ([]vcodigo.Entry, error) {
		l, err := s.folderHead(cctx, p, unchangedSince(cctx, tx, dir), dir.Path) // una por tramos trae más de una entrada: no compacta
		return l.Entries, err
	}
	out := map[string][]vcodigo.Entry{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, d := range dirs {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			defer obs.Rescue("web.navegacion")
			if ch := compactChain(d, list, maxCadena); len(ch) > 1 {
				mu.Lock()
				out[d.Path] = ch
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return out
}

// chainCrumbs son los tramos de una cadena, cada uno con el enlace a su carpeta.
func chainCrumbs(l vbase.CodeLinks, chain []vcodigo.Entry) []vbase.Crumb {
	out := make([]vbase.Crumb, len(chain))
	for i, e := range chain {
		out[i] = vbase.Crumb{Label: e.Name, Href: l.Tree(e.Path)}
	}
	return out
}

// ---------- árbol lateral ----------

// maxNivelArbol es lo más que se pinta de una carpeta en el árbol lateral; el resto se resume con «y N más».
const maxNivelArbol = 300

// arbolNivel arma las entradas de rel. open son las carpetas que vienen abiertas (el camino de la ruta actual).
func (s *Server) arbolNivel(ctx context.Context, p store.Project, l vbase.CodeLinks, rel, current string, open map[string]bool) (vbase.ArbolNivel, error) {
	head, err := s.folderHead(ctx, p, l.Tx, rel)
	if err != nil {
		return vbase.ArbolNivel{}, err
	}
	var nv vbase.ArbolNivel
	shown := head.Entries[:min(len(head.Entries), maxNivelArbol)]
	if rest := head.Total - len(shown); rest > 0 {
		nv.More, nv.MoreHref = rest, l.Tree(rel)
	}
	for _, e := range shown {
		n := vbase.ArbolNodo{Name: e.Name, Path: e.Path, Dir: e.Dir, Symlink: e.Symlink, Current: e.Path == current}
		if e.Dir {
			n.Href = l.Tree(e.Path)
			n.URL = l.ArbolURL(e.Path)
			if open[e.Path] {
				if sub, err := s.arbolNivel(ctx, p, l, e.Path, current, open); err == nil {
					n.Open, n.Nivel = true, &sub
				}
			}
		} else {
			n.Href = l.File(e.Path)
		}
		nv.Nodes = append(nv.Nodes, n)
	}
	return nv, nil
}

// screenCookie la pone el navegador (web/src/js/shell.js) con la media query de arbol.css: «estrecho» o «ancho». Con
// «estrecho» el árbol lateral va oculto y la página no lo manda.
const screenCookie = "jighub_pantalla"

func narrowScreen(r *http.Request) bool {
	c, err := r.Cookie(screenCookie)
	return err == nil && c.Value == "estrecho"
}

// arbolRaiz es la raíz del árbol con el camino de rel abierto. En una carpeta, la carpeta misma viene abierta; en un archivo,
// sus carpetas.
func (s *Server) arbolRaiz(ctx context.Context, p store.Project, l vbase.CodeLinks, rel string, isFile bool) (vbase.ArbolNivel, error) {
	open := map[string]bool{}
	if rel != "" {
		parts := strings.Split(rel, "/")
		if isFile {
			parts = parts[:len(parts)-1]
		}
		acc := ""
		for _, seg := range parts {
			acc = path.Join(acc, seg)
			open[acc] = true
		}
	}
	return s.arbolNivel(ctx, p, l, "", rel, open)
}

// arbolFor arma el árbol lateral de la página de rel. Si no se puede leer la raíz devuelve nil: la página sigue sin panel.
// Con estrecho no lee ninguna carpeta: el panel va sin entradas y con la dirección que las pide.
func (s *Server) arbolFor(ctx context.Context, p store.Project, l vbase.CodeLinks, rel string, isFile, estrecho bool) *vbase.ArbolVM {
	src := l.Base + "|" + l.Trunk + "|punta"
	if !l.AtTip {
		src = l.Base + "|" + l.Trunk + "|@" + strconv.FormatUint(l.Tx, 10)
	}
	vm := &vbase.ArbolVM{Base: l.Base, Src: src, Current: rel}
	if estrecho {
		// Siempre con el @N de la página; «punta» dice que sus enlaces van sin él, como los que pintaría ella.
		fijo := l
		fijo.AtTip = false
		vm.Pide = fijo.ArbolURL("") + "?actual=" + url.QueryEscape(rel)
		if l.AtTip {
			vm.Pide += "&punta=1"
		}
		dir := path.Dir(rel)
		if dir == "." {
			dir = ""
		}
		vm.Carpeta = l.Tree(dir)
		return vm
	}
	root, err := s.arbolRaiz(ctx, p, l, rel, isFile)
	if err != nil {
		return nil
	}
	vm.Root = root
	return vm
}

// arbolLateral responde con las entradas de una carpeta como fragmento HTML (`<li>` listos para el `<ul role="group">` del panel).
// `/arbol-lateral/[@N/]ruta`; sin @N, la punta. La raíz con `?actual=archivo` es el panel entero de la página de ese archivo,
// para el que llegó vacío; con `punta=1` sus enlaces van sin @N.
func (s *Server) arbolLateral(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, ref, cr, ok := s.codeRefOf(w, r, ref, r.PathValue("path"))
	if !ok {
		return
	}
	tx, hasRef, rel := cr.Tx, cr.HasRef, cr.Rest
	rel, err := cleanPath(rel)
	if err != nil {
		s.notFound(w, r)
		return
	}
	st, err := s.loadStatus(ctx, ref.Project)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	rf, ok := s.resolveRef(w, r, st, tx, hasRef)
	if !ok {
		return
	}
	l := vbase.CodeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: rf.Tx, AtTip: rf.AtTip}
	q := r.URL.Query()
	entero := rel == "" && q.Has("actual")
	var nv vbase.ArbolNivel
	if entero {
		l.AtTip = l.AtTip || q.Get("punta") == "1"
		nv, err = s.arbolRaiz(ctx, ref.Project, l, q.Get("actual"), true)
	} else {
		nv, err = s.arbolNivel(ctx, ref.Project, l, rel, "", nil)
	}
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			s.jigdFail(w, r, err)
			return
		}
		nv = vbase.ArbolNivel{Missing: textos.CodigoVerCarpetaNoExiste.T(ctx, rf.Tx)}
	}
	if hasRef && !entero { // la punta y el panel entero se quedan con lo de cualquier página de sesión
		w.Header().Set("Cache-Control", cacheSoloPublico(ref.Project, cacheInmutable))
	}
	nivel := 1
	if rel != "" {
		nivel = strings.Count(rel, "/") + 2
	}
	s.render(w, r, http.StatusOK, vcodigo.ArbolNivelView(nv, nivel))
}

// ---------- autoría anterior ----------

// ---------- zonas protegidas ----------
