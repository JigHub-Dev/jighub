package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"jighub/internal/blame"
	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/store"
)

// Navegación del explorador: carpetas compactadas (`a/b/c/`), árbol lateral que se carga por demanda, enlace a la autoría anterior
// de cada bloque y la insignia de zona protegida. Todo cuelga de un @N inmutable salvo las zonas, que son las de la política vigente.

// treeMemo lista una carpeta de @tx ENTERA y la guarda sin vencer. Para solo enseñarla está folderHead.
func (s *Server) treeMemo(ctx context.Context, p store.Project, tx uint64, rel string) ([]Entry, error) {
	if l, ok := peek[Listing](s.cache, tramoKey(ctx, p, tx, 0, rel)); ok && l.Whole() {
		return l.Entries, nil
	}
	return memo(s.cache, treeKey(ctx, p, tx, rel), forever, func() ([]Entry, error) {
		return listTree(ctx, s.jd, p.JigdProject, tx, rel)
	})
}

func treeKey(ctx context.Context, p store.Project, tx uint64, rel string) string {
	return fmt.Sprintf("tree:%s:%d:%s", scopeKey(ctx, p), tx, rel)
}

// treeSeen es la lectura de un recorrido del árbol entero: aprovecha lo que treeMemo ya tiene, pero no guarda lo que lee, porque
// miles de carpetas echarían de la memoria todo lo demás.
func (s *Server) treeSeen(ctx context.Context, p store.Project, tx uint64, rel string) ([]Entry, error) {
	if es, ok := peek[[]Entry](s.cache, treeKey(ctx, p, tx, rel)); ok {
		return es, nil
	}
	if l, ok := peek[Listing](s.cache, tramoKey(ctx, p, tx, 0, rel)); ok && l.Whole() {
		return l.Entries, nil
	}
	return listTree(ctx, s.jd, p.JigdProject, tx, rel)
}

// ---------- carpetas por tramos ----------

// maxTreeLimit es lo más que `tree` de jig da en un tramo.
const maxTreeLimit = 10000

// tramoKey es la clave del tramo de rel que empieza en la posición from (desde 0).
func tramoKey(ctx context.Context, p store.Project, tx uint64, from int, rel string) string {
	return fmt.Sprintf("treep:%s:%d:%d:%s", scopeKey(ctx, p), tx, from, rel)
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
	val, err := zero, errors.New("la lectura de la carpeta se cortó") // lo que reciben los demás si load entra en pánico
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
	if es, ok := peek[[]Entry](s.cache, treeKey(ctx, p, tx, rel)); ok && len(es) <= folderPageSize {
		return Listing{Entries: es, Total: len(es)}, nil
	}
	return treeShared(ctx, s.cache, tramoKey(ctx, p, tx, 0, rel), func(ctx context.Context) (Listing, error) {
		return listTramo(ctx, s.jd, p.JigdProject, tx, rel, folderPageSize, "")
	})
}

// folderSlice da las entradas [from, to) de la carpeta que empieza en head (folderBounds: from es múltiplo de folderPageSize).
// En una carpeta por tramos, jig solo sabe seguir desde un nombre: lo que queda antes de from se salta de maxTreeLimit en
// maxTreeLimit.
func (s *Server) folderSlice(ctx context.Context, p store.Project, tx uint64, rel string, head Listing, from, to int) ([]Entry, error) {
	if head.Whole() {
		return head.Entries[from:to], nil
	}
	if from == 0 {
		return head.Entries, nil
	}
	l, err := treeShared(ctx, s.cache, tramoKey(ctx, p, tx, from, rel), func(ctx context.Context) (Listing, error) {
		after := head.Next
		for skip := from - len(head.Entries); skip > 0; {
			l, err := listTramo(ctx, s.jd, p.JigdProject, tx, rel, min(skip, maxTreeLimit), after)
			if err != nil {
				return Listing{}, err
			}
			if l.Next == "" {
				return Listing{}, fmt.Errorf("jig dio menos entradas de %s en @%d de las que dijo que hay", rel, tx)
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
	return treeShared(ctx, s.cache, fmt.Sprintf("tree-readme:%s:%d:%s", scopeKey(ctx, p), tx, rel), func(ctx context.Context) (string, error) {
		var found []Entry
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
func compactChain(first Entry, list func(rel string) ([]Entry, error), tope int) []Entry {
	chain := []Entry{first}
	cur := first
	for len(chain) < tope {
		kids, err := list(cur.Path)
		if err != nil || len(kids) != 1 || !kids[0].Dir {
			break
		}
		cur = kids[0]
		chain = append(chain, cur)
	}
	return chain
}

// compactRows da, por la ruta de cada carpeta de entries que compacta, su cadena. Una carpeta sin archivos debajo no se mira
// (`files` es 0). Las lecturas van en paralelo, comparten caché con el explorador y, si tardan, la fila queda sin compactar.
func (s *Server) compactRows(ctx context.Context, p store.Project, tx uint64, entries []Entry) map[string][]Entry {
	var dirs []Entry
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
	list := func(rel string) ([]Entry, error) {
		l, err := s.folderHead(cctx, p, tx, rel) // una por tramos trae más de una entrada: no compacta
		return l.Entries, err
	}
	out := map[string][]Entry{}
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
func chainCrumbs(l codeLinks, chain []Entry) []Crumb {
	out := make([]Crumb, len(chain))
	for i, e := range chain {
		out[i] = Crumb{Label: e.Name, Href: l.Tree(e.Path)}
	}
	return out
}

// ---------- árbol lateral ----------

// maxNivelArbol es lo más que se pinta de una carpeta en el árbol lateral; el resto se resume con «y N más».
const maxNivelArbol = 300

// ArbolNodo es una entrada del árbol lateral.
type ArbolNodo struct {
	Name    string
	Path    string
	Href    string
	URL     string // fragmento con sus hijos (solo carpetas)
	Dir     bool
	Symlink bool
	Current bool
	Open    bool
	Nivel   *ArbolNivel // sus hijos, si la carpeta viene abierta de servidor
}

// ArbolNivel son las entradas de una carpeta.
type ArbolNivel struct {
	Nodes    []ArbolNodo
	More     int    // entradas que no se pintan
	MoreHref string // la carpeta, para ver todas
	Missing  string // la carpeta ya no existe en este @N
}

// ArbolVM es el árbol lateral de una página de carpeta o de archivo.
type ArbolVM struct {
	Base    string
	Src     string // identidad del panel: si no cambia entre páginas, la navegación no lo toca (morph.js)
	Current string // ruta que se mira
	Root    ArbolNivel
}

// arbolNivel arma las entradas de rel. open son las carpetas que vienen abiertas (el camino de la ruta actual).
func (s *Server) arbolNivel(ctx context.Context, p store.Project, l codeLinks, rel, current string, open map[string]bool) (ArbolNivel, error) {
	head, err := s.folderHead(ctx, p, l.Tx, rel)
	if err != nil {
		return ArbolNivel{}, err
	}
	var nv ArbolNivel
	shown := head.Entries[:min(len(head.Entries), maxNivelArbol)]
	if rest := head.Total - len(shown); rest > 0 {
		nv.More, nv.MoreHref = rest, l.Tree(rel)
	}
	for _, e := range shown {
		n := ArbolNodo{Name: e.Name, Path: e.Path, Dir: e.Dir, Symlink: e.Symlink, Current: e.Path == current}
		if e.Dir {
			n.Href = l.Tree(e.Path)
			n.URL = l.arbolURL(e.Path)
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

// arbolURL es la dirección del fragmento con las entradas de una carpeta.
func (l codeLinks) arbolURL(rel string) string {
	return l.Base + "/arbol-lateral/" + l.at() + escPath(rel)
}

// arbolFor arma el árbol lateral de la página de rel. En una carpeta, la carpeta misma viene abierta; en un archivo, sus carpetas.
// Si no se puede leer la raíz devuelve nil: la página sigue sin panel.
func (s *Server) arbolFor(ctx context.Context, p store.Project, l codeLinks, rel string, isFile bool) *ArbolVM {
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
	root, err := s.arbolNivel(ctx, p, l, "", rel, open)
	if err != nil {
		return nil
	}
	src := l.Base + "|" + l.Trunk + "|punta"
	if !l.AtTip {
		src = l.Base + "|" + l.Trunk + "|@" + strconv.FormatUint(l.Tx, 10)
	}
	return &ArbolVM{Base: l.Base, Src: src, Current: rel, Root: root}
}

// arbolLateral responde con las entradas de una carpeta como fragmento HTML (`<li>` listos para el `<ul role="group">` del panel).
// `/arbol-lateral/[@N/]ruta`; sin @N, la punta.
func (s *Server) arbolLateral(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
	l := codeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: rf.Tx, AtTip: rf.AtTip}
	nv, err := s.arbolNivel(ctx, ref.Project, l, rel, "", nil)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			s.jigdFail(w, r, err)
			return
		}
		nv = ArbolNivel{Missing: "Esta carpeta no existe en @" + strconv.FormatUint(rf.Tx, 10) + "."}
	}
	if hasRef { // la punta se queda con lo de cualquier página de sesión
		w.Header().Set("Cache-Control", cacheSoloPublico(ref.Project, cacheInmutable))
	}
	nivel := 1
	if rel != "" {
		nivel = strings.Count(rel, "/") + 2
	}
	s.render(w, r, http.StatusOK, arbolNivelView(nv, nivel))
}

// ---------- autoría anterior ----------

// priorTouch es un toque de la ruta del archivo en el índice (de los más nuevos a los más viejos).
type priorTouch struct {
	Tx uint64
	Op string
}

// existedBefore dice si el archivo existía con esta ruta justo antes de que el @N tx lo cambiara: su último toque anterior no es
// un borrado. Si no hay toques anteriores solo se asume que existía cuando la historia leída llegó al tope (pudo recortarse).
func existedBefore(hist []priorTouch, tx uint64, truncated bool) bool {
	for _, h := range hist {
		if h.Tx < tx {
			return h.Op != "delete"
		}
	}
	return truncated
}

// maxHistArchivo es lo que fillAuthor lee de la historia de un archivo.
const maxHistArchivo = 1000

// fillPrior pone en cada línea de la autoría el enlace a ver el archivo en el @N anterior al cambio de su bloque, o el motivo por el
// que no lo hay. La línea del ancla es la primera del bloque tal como está hoy: puede haberse movido en @N-1.
func (vm *FileVM) fillPrior(res blame.Result) {
	truncated := len(vm.Hist) >= maxHistArchivo
	renamed := len(res.RenamedFrom) > 0
	for i := 0; i < len(vm.Blame); {
		j := i
		for j < len(vm.Blame) && vm.Blame[j].Tx == vm.Blame[i].Tx {
			j++
		}
		tx := vm.Blame[i].Tx
		href, why := "", ""
		if tx > 1 && existedBefore(vm.Hist, tx, truncated) {
			href = vm.L.codeAt(tx-1).File(vm.Path) + "#L" + strconv.Itoa(i+1)
		} else if renamed {
			why = "Con esta ruta el archivo no existía antes de este cambio: antes se llamaba distinto."
		} else {
			why = "Este cambio creó el archivo: antes no hay autoría que ver."
		}
		for k := i; k < j; k++ {
			vm.Blame[k].Prior, vm.Blame[k].NoPrior = href, why
		}
		i = j
	}
}

// ---------- zonas protegidas ----------

// Title es el texto largo de la insignia: qué zona, qué patrones y quién decide.
func (n ZoneNote) Title(dir bool) string {
	t := "Zona protegida «" + n.Name() + "»"
	if len(n.Zones) > 1 {
		t = "Zonas protegidas «" + n.Name() + "»"
	}
	if len(n.Rules) > 0 {
		t += " (patrones: " + strings.Join(n.Rules, ", ") + ")"
	}
	cosa := "esta ruta"
	if dir {
		cosa = "algo dentro de esta carpeta"
	}
	return t + ". Un cambio que toque " + cosa + " espera a una persona con permiso para aprobar en el proyecto. Según la política de zonas vigente."
}

// zonesFor dice cuáles de las rutas caen en una zona protegida (las que jig retendría para aprobación). Pregunta a jig con
// `zone_for` (hasta maxZoneChecks rutas, 8 a la vez, caché de 30 s) solo si la política está activa y tiene zonas; sin dato no hay nota.
func (s *Server) zonesFor(ctx context.Context, p store.Project, paths []string) map[string]*ZoneNote {
	if jigd.TrunkOf(ctx) != "" { // la política de zonas que se enseña es la de principal
		return nil
	}
	pol, err := memo(s.cache, "policy:"+jigKey(p), 30*time.Second, func() (jigd.ApprovalPolicy, error) { return s.jd.ApprovalPolicy(ctx, p.JigdProject) })
	if err != nil || !pol.Enabled || len(pol.Zones) == 0 {
		return nil
	}
	if len(paths) > maxZoneChecks {
		paths = paths[:maxZoneChecks]
	}
	out := map[string]*ZoneNote{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, pth := range paths {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			defer obs.Rescue("web.navegacion")
			zf, err := memo(s.cache, "zonefor:"+jigKey(p)+":"+pth, 30*time.Second, func() (jigd.ZoneFor, error) { return s.jd.ZoneFor(ctx, p.JigdProject, pth) })
			if err != nil || !zf.Held || len(zf.Zones) == 0 {
				return
			}
			n := &ZoneNote{}
			for _, z := range zf.Zones {
				n.Zones = append(n.Zones, z.Zone)
				n.Rules = appendNew(n.Rules, z.Rule...)
			}
			mu.Lock()
			out[pth] = n
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

// ZoneGroup es una zona que toca una comparación, con cuántos de sus archivos caen en ella.
type ZoneGroup struct {
	Note  ZoneNote
	Files int
}
