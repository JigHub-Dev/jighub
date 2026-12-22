package web

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sync/errgroup"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Descargas: el código de un @N (o de una carpeta) como tar.gz o zip, armado en flujo mientras se envía. Nada se junta en memoria salvo
// una ventana de archivos pequeños leídos por adelantado. Un @N es inmutable y el orden y las fechas son fijos, así que dos descargas
// del mismo @N dan los mismos bytes.

const (
	descargaMaxBytes  = 512 << 20 // tope del contenido total (suma de tamaños)
	descargaMaxFiles  = 50_000    // tope de archivos y enlaces
	descargaSimult    = 3         // descargas a la vez por proyecto
	descargaReintento = 10        // Retry-After del 429, en segundos
	descargaListaPar  = 4         // `tree` simultáneos al recorrer carpetas
	descargaVentana   = 8         // archivos pequeños leídos por adelantado
	descargaPequeno   = 1 << 20   // hasta aquí un archivo se lee entero por adelantado
)

// descargasPuerta reparte las descargas simultáneas por proyecto. Su valor cero sirve con los topes por defecto; las pruebas bajan los topes.
type descargasPuerta struct {
	mu       sync.Mutex
	en       map[uuid.UUID]int
	maxBytes int64
	maxFiles int
	simult   int
	total    int // descargas en curso en este proceso
	maxTotal int // tope de ellas entre todos los proyectos (JIGHUB_MAX_DOWNLOADS); 0, sin tope

	de    map[uuid.UUID]int // por persona (con sus agentes) o, sin cuenta, por dirección
	anons int               // las de todos los visitantes sin cuenta
}

// cupos es cuántas descargas a la vez caben a una persona (la cuarta parte de los puestos) y a todos los visitantes juntos (la mitad).
func (g *descargasPuerta) cupos() (persona, anonimos int) {
	if g.maxTotal <= 0 {
		return descargaSimult - 1, 0
	}
	return max(g.maxTotal/4, 1), max(g.maxTotal/2, 1)
}

// entrarPersona toma un puesto de quien pide; false si ya tiene los suyos.
func (g *descargasPuerta) entrarPersona(who uuid.UUID, anon bool) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	persona, anonimos := g.cupos()
	if g.de[who] >= persona || anon && anonimos > 0 && g.anons >= anonimos {
		return false
	}
	if g.de == nil {
		g.de = map[uuid.UUID]int{}
	}
	g.de[who]++
	if anon {
		g.anons++
	}
	return true
}

func (g *descargasPuerta) salirPersona(who uuid.UUID, anon bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.de[who] <= 0 {
		return
	}
	if g.de[who]--; g.de[who] == 0 {
		delete(g.de, who)
	}
	if anon {
		g.anons--
	}
}

// cargoDescarga dice a quién se le cuenta una descarga: a la persona o el responsable del agente que la pide y, sin cuenta, a su
// dirección. El contexto que devuelve es el que aparta la memoria.
func cargoDescarga(ctx context.Context, u *store.User) (cargo context.Context, who uuid.UUID, anon bool) {
	cargo = ctx
	if u != nil {
		cargo = authz.WithActor(ctx, func() authz.Actor { return actorOf(u) })
		switch {
		case u.ResponsibleUserID != nil:
			cargo = tope.ChargeTo(cargo, *u.ResponsibleUserID)
		case u.ResponsibleOrgID != nil:
			cargo = tope.ChargeTo(cargo, *u.ResponsibleOrgID)
		}
	}
	who, _, anon = tope.Who(cargo)
	return cargo, who, anon
}

func (g *descargasPuerta) topes() (bytes int64, files, simult int) {
	bytes, files, simult = g.maxBytes, g.maxFiles, g.simult
	if bytes <= 0 {
		bytes = descargaMaxBytes
	}
	if files <= 0 {
		files = descargaMaxFiles
	}
	if simult <= 0 {
		simult = descargaSimult
	}
	return
}

// entrar reserva un puesto del proyecto; false si ya están todos ocupados.
func (g *descargasPuerta) entrar(id uuid.UUID) bool {
	_, _, simult := g.topes()
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.en == nil {
		g.en = map[uuid.UUID]int{}
	}
	if g.en[id] >= simult || g.maxTotal > 0 && g.total >= g.maxTotal {
		return false
	}
	g.en[id]++
	g.total++
	return true
}

func (g *descargasPuerta) salir(id uuid.UUID) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.en[id] > 0 {
		g.en[id]--
		g.total--
	}
}

// parseDescarga entiende el último segmento de la ruta: `@85.tar.gz`, `punta.zip` o `<marcador>.tar.gz` (`produccion`, `v1.4`,
// `verde`). Con un @N, marker es vacío; con un marcador o `punta`, tx es 0.
func parseDescarga(file string) (tx uint64, marker, format string, ok bool) {
	for _, f := range []string{"tar.gz", "zip"} {
		stem, found := strings.CutSuffix(file, "."+f)
		if !found {
			continue
		}
		if n, found := strings.CutPrefix(stem, "@"); found {
			v, err := strconv.ParseUint(n, 10, 64)
			if err != nil || v == 0 {
				return 0, "", "", false
			}
			return v, "", f, true
		}
		if isMarkerName(stem) {
			return 0, stem, f, true
		}
	}
	return 0, "", "", false
}

// descargaItem es una entrada del archivo: Rel va relativa a la carpeta que se descarga.
type descargaItem struct {
	Rel  string
	Kind string // dir | file | symlink
	Size int64
	Exec bool
}

// errDescargaGrande avisa que el contenido pasa un tope; con Bytes y Files en cero solo se sabe que lo pasó.
type errDescargaGrande struct {
	Bytes int64
	Files int
}

func (e *errDescargaGrande) Error() string { return "la descarga pasa el tope" }

// descargaCaminante lista el árbol de una carpeta de @N cuidando los topes. Los `tree` van en paralelo (acotados) y el orden de
// salida sigue siendo el de los nombres.
type descargaCaminante struct {
	jd       *jigd.Client
	project  string
	tx       uint64
	sem      chan struct{}
	files    atomic.Int64
	bytes    atomic.Int64
	maxFiles int64
	maxBytes int64
}

func (c *descargaCaminante) tree(ctx context.Context, abs string) ([]jigd.TreeEntry, error) {
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	tr, err := c.jd.Tree(ctx, c.project, c.tx, abs)
	return tr.Entries, err
}

// recorre devuelve, en orden de nombre y de profundidad primero, todo lo que hay bajo una carpeta ya listada.
func (c *descargaCaminante) recorre(ctx context.Context, abs, rel string, entries []jigd.TreeEntry) ([]descargaItem, error) {
	entries = append([]jigd.TreeEntry(nil), entries...)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	out := make([][]descargaItem, len(entries))
	g, gctx := errgroup.WithContext(ctx)
	for i, e := range entries {
		if e.Name == "" || e.Name == "." || e.Name == ".." || strings.ContainsAny(e.Name, "/\\\x00") {
			err := fmt.Errorf("jigd devolvió un nombre que no se puede archivar: %q", e.Name)
			g.Go(func() error { return err })
			break
		}
		erel := path.Join(rel, e.Name)
		switch e.Kind {
		case "dir":
			out[i] = []descargaItem{{Rel: erel, Kind: "dir"}}
			eabs := path.Join(abs, e.Name)
			g.Go(func() (err error) {
				defer obs.Rescue("web.descarga", &err)
				sub, err := c.tree(gctx, eabs)
				if err != nil {
					return err
				}
				items, err := c.recorre(gctx, eabs, erel, sub)
				out[i] = append(out[i], items...)
				return err
			})
		case "file", "symlink":
			size := e.Size
			if e.Kind == "symlink" {
				size = 0
			}
			if c.files.Add(1) > c.maxFiles || c.bytes.Add(size) > c.maxBytes {
				g.Go(func() error { return &errDescargaGrande{} })
				break
			}
			exec := false
			if m, err := strconv.ParseUint(e.Mode, 8, 32); err == nil {
				exec = m&0o111 != 0
			}
			out[i] = []descargaItem{{Rel: erel, Kind: e.Kind, Size: size, Exec: exec}}
		default:
			err := fmt.Errorf("jigd devolvió una entrada de tipo %q en %s", e.Kind, path.Join(abs, e.Name))
			g.Go(func() error { return err })
		}
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	var flat []descargaItem
	for _, o := range out {
		flat = append(flat, o...)
	}
	return flat, nil
}

// descargaNombre arma el prefijo del archivo y su nombre: `proyecto-@85`, `proyecto-src-web-@85` o, pedido por un marcador,
// `proyecto-produccion-@85`.
func descargaNombre(slug, rel, marker string, tx uint64) string {
	parts := []string{slug}
	if rel != "" {
		parts = append(parts, strings.ReplaceAll(rel, "/", "-"))
	}
	if marker != "" {
		parts = append(parts, marker)
	}
	return strings.Join(parts, "-") + "-@" + strconv.FormatUint(tx, 10)
}

// descargaDisposition escapa el nombre para Content-Disposition (RFC 6266/2231).
func descargaDisposition(name string) string {
	clean := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || r == '"' || r == '\\' || r == '/' {
			return '_'
		}
		return r
	}, name)
	return mime.FormatMediaType("attachment", map[string]string{"filename": clean})
}

// ---------- escritores de formato ----------

// escritorDescarga es lo común de tar.gz y zip: el contenido de cada archivo se entrega con `write`.
type escritorDescarga interface {
	Dir(name string) error
	File(name string, size int64, exec bool, write func(io.Writer) (int64, error)) error
	Symlink(name, target string) error
	Close() error
}

type escritorTar struct {
	gz  *gzip.Writer
	tw  *tar.Writer
	mod time.Time
}

func nuevoEscritorTar(w io.Writer, mod time.Time) *escritorTar {
	gz := gzip.NewWriter(w) // sin nombre ni fecha en la cabecera: mismos bytes para el mismo contenido
	return &escritorTar{gz: gz, tw: tar.NewWriter(gz), mod: mod}
}

func (e *escritorTar) Dir(name string) error {
	return e.tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: name + "/", Mode: 0o755, ModTime: e.mod})
}

func (e *escritorTar) File(name string, size int64, exec bool, write func(io.Writer) (int64, error)) error {
	mode := int64(0o644)
	if exec {
		mode = 0o755
	}
	if err := e.tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Size: size, Mode: mode, ModTime: e.mod}); err != nil {
		return err
	}
	n, err := write(e.tw)
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("%s: jigd entregó %d bytes y el árbol decía %d", name, n, size)
	}
	return nil
}

func (e *escritorTar) Symlink(name, target string) error {
	return e.tw.WriteHeader(&tar.Header{Typeflag: tar.TypeSymlink, Name: name, Linkname: target, Mode: 0o777, ModTime: e.mod})
}

func (e *escritorTar) Close() error {
	if err := e.tw.Close(); err != nil {
		return err
	}
	return e.gz.Close()
}

type escritorZip struct {
	zw  *zip.Writer
	mod time.Time
}

func (e *escritorZip) Dir(name string) error {
	h := &zip.FileHeader{Name: name + "/", Method: zip.Store, Modified: e.mod}
	h.SetMode(os.ModeDir | 0o755)
	_, err := e.zw.CreateHeader(h)
	return err
}

func (e *escritorZip) File(name string, size int64, exec bool, write func(io.Writer) (int64, error)) error {
	h := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: e.mod}
	mode := os.FileMode(0o644)
	if exec {
		mode = 0o755
	}
	h.SetMode(mode)
	w, err := e.zw.CreateHeader(h)
	if err != nil {
		return err
	}
	n, err := write(w)
	if err != nil {
		return err
	}
	if n != size {
		return fmt.Errorf("%s: jigd entregó %d bytes y el árbol decía %d", name, n, size)
	}
	return nil
}

func (e *escritorZip) Symlink(name, target string) error {
	h := &zip.FileHeader{Name: name, Method: zip.Store, Modified: e.mod}
	h.SetMode(os.ModeSymlink | 0o777)
	w, err := e.zw.CreateHeader(h)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, target)
	return err
}

func (e *escritorZip) Close() error { return e.zw.Close() }

// ---------- lectura por adelantado ----------

// adelanto es el contenido de un archivo pequeño (o el destino de un enlace) leído mientras se escribe lo anterior.
type adelanto struct {
	done chan struct{}
	data []byte
	err  error
}

// quiereAdelanto dice si un item se lee por adelantado: los enlaces (su destino) y los archivos pequeños.
func quiereAdelanto(it descargaItem) bool {
	return it.Kind == "symlink" || (it.Kind == "file" && it.Size <= descargaPequeno)
}

// escribeDescarga recorre los items en orden y los pasa al escritor. Los archivos pequeños y los enlaces se leen con hasta
// descargaVentana peticiones por adelantado; los grandes se entregan en flujo, por trozos.
func (s *Server) escribeDescarga(ctx context.Context, project string, tx uint64, root string, prefix string, items []descargaItem, esc escritorDescarga) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	abs := func(it descargaItem) string { return path.Join(root, it.Rel) }
	futs := make(chan *adelanto, descargaVentana) // en el mismo orden que los items que piden adelanto
	go func() {
		defer close(futs)
		for _, it := range items {
			if !quiereAdelanto(it) {
				continue
			}
			f := &adelanto{done: make(chan struct{})}
			select {
			case futs <- f:
			case <-ctx.Done():
				return
			}
			go func() {
				defer close(f.done)
				defer obs.Rescue("web.descarga", &f.err)
				if it.Kind == "symlink" {
					info, err := s.jd.Cat(ctx, project, tx, abs(it))
					f.data, f.err = []byte(info.Target), err
					if err == nil && info.Target == "" {
						f.err = errors.New("jigd no dio el destino del enlace")
					}
					return
				}
				f.data, _, f.err = s.jd.ReadFile(ctx, project, tx, abs(it), it.Size)
			}()
		}
	}()
	if err := esc.Dir(prefix); err != nil {
		return err
	}
	for _, it := range items {
		if err := ctx.Err(); err != nil {
			return err
		}
		name := prefix + "/" + it.Rel
		if it.Kind == "dir" {
			if err := esc.Dir(name); err != nil {
				return err
			}
			continue
		}
		if !quiereAdelanto(it) {
			if err := esc.File(name, it.Size, it.Exec, func(w io.Writer) (int64, error) {
				return s.jd.StreamContent(ctx, project, tx, abs(it), w)
			}); err != nil {
				return fmt.Errorf("%s: %w", it.Rel, err)
			}
			continue
		}
		var f *adelanto
		select {
		case f = <-futs:
		case <-ctx.Done():
			return ctx.Err()
		}
		select {
		case <-f.done:
		case <-ctx.Done():
			return ctx.Err()
		}
		if f.err != nil {
			return fmt.Errorf("%s: %w", it.Rel, f.err)
		}
		if it.Kind == "symlink" {
			if err := esc.Symlink(name, string(f.data)); err != nil {
				return err
			}
			continue
		}
		if err := esc.File(name, it.Size, it.Exec, func(w io.Writer) (int64, error) { return io.Copy(w, bytes.NewReader(f.data)) }); err != nil {
			return fmt.Errorf("%s: %w", it.Rel, err)
		}
	}
	return esc.Close()
}

// txTime es la hora de entrada de @tx: la del índice del tronco, o la de `show` si el índice aún no lo tiene.
func (s *Server) txTime(ctx context.Context, p store.Project, tx uint64) time.Time {
	if recs, err := s.records(ctx, p, []int64{int64(tx)}); err == nil {
		if r, ok := recs[int64(tx)]; ok && r.LandedAt.Valid {
			return r.LandedAt.Time
		}
	}
	if sh, err := memo(s.cache, fmt.Sprintf("show:%s:%d", jigKey(p), tx), forever, func() (jigd.Show, error) {
		return s.jd.Show(ctx, p.JigdProject, tx)
	}); err == nil && sh.TimeUnixMs > 0 {
		return time.UnixMilli(sh.TimeUnixMs)
	}
	return time.Unix(0, 0)
}

// ---------- la ruta ----------

// codeDownload sirve /descargar/@N.{tar.gz,zip}, /descargar/punta.{tar.gz,zip} y /descargar/<marcador>.{tar.gz,zip}, con
// ?ruta=carpeta. Un @N y un marcador fijo son inmutables; la punta no se guarda y un marcador móvil se revalida cada vez.
func (s *Server) codeDownload(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	file := r.PathValue("file")
	if t := s.otroTronco(r, ref.Project, strings.TrimSuffix(strings.TrimSuffix(file, ".zip"), ".tar.gz")); t != "" {
		s.fail(w, r, http.StatusNotFound, "Las descargas solo cubren principal", "En el tronco "+t+" puedes abrir cada archivo y bajarlo con «Descargar».")
		return
	}
	tx, marker, format, ok := parseDescarga(file)
	if !ok {
		s.notFound(w, r)
		return
	}
	rel, err := cleanPath(r.URL.Query().Get("ruta"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	p := ref.Project
	atTip := marker == "punta"
	cache := cacheSoloPublico(p, cacheInmutable)
	var rf RefInfo
	mark := "" // el marcador que va en el nombre del archivo
	if marker != "" && !atTip {
		m, names, found, err := s.findMarker(ctx, p, marker)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		if !found {
			s.noMarker(w, r, marker, names)
			return
		}
		rf, mark = RefInfo{Tx: m.Tx}, m.Name // jig garantiza que ese @N existe
		if m.Kind != "fixed" {
			cache = "private, no-cache"
		}
	} else {
		st, err := s.loadStatus(ctx, p)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		if rf, ok = s.resolveRef(w, r, st, tx, !atTip); !ok {
			return
		}
		if atTip {
			cache = "no-store"
		}
	}
	maxBytes, maxFiles, _ := s.descargas.topes()

	// El etag no depende del contenido, solo de qué se pide: un @N no cambia nunca.
	etag := fmt.Sprintf(`W/"descarga-%s-%d-%s-%s"`, mark, rf.Tx, format, strings.ReplaceAll(rel, `"`, ""))
	if !atTip && r.Header.Get("If-None-Match") == etag {
		w.Header().Set("Cache-Control", cache)
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}

	cargo, quien, anonimo := cargoDescarga(ctx, u)
	if !s.descargas.entrarPersona(quien, anonimo) {
		obs.CountRateLimited(obs.LimiterDescargas)
		w.Header().Set("Retry-After", strconv.Itoa(descargaReintento))
		person, anonymous := s.descargas.cupos()
		limit := fmt.Sprintf("Se permiten %d a la vez por persona", person)
		if anonimo && anonymous > 0 {
			limit += fmt.Sprintf(" y %d sin cuenta en toda la instalación", anonymous)
		}
		s.fail(w, r, http.StatusTooManyRequests, "Hay demasiadas descargas a la vez", limit+". Espera a que termine alguna y vuelve a intentarlo.")
		return
	}
	defer s.descargas.salirPersona(quien, anonimo)
	if !s.descargas.entrar(p.ID) {
		obs.CountRateLimited(obs.LimiterDescargas)
		w.Header().Set("Retry-After", strconv.Itoa(descargaReintento))
		s.fail(w, r, http.StatusTooManyRequests, "Hay demasiadas descargas a la vez", "Se permiten "+strconv.Itoa(descargaSimultDe(&s.descargas))+" a la vez por proyecto, con un tope para toda la instalación. Vuelve a intentarlo en unos segundos.")
		return
	}
	defer s.descargas.salir(p.ID)
	// La memoria se aparta con el puesto ya tomado y solo mientras se arma y se envía: son los búferes, no el archivo entero.
	_, soltar, err := tope.Heavy.Reserve(cargo, capped(downloadMemory))
	if err != nil {
		if ctx.Err() == nil {
			s.jigdFail(w, r, err)
		}
		return
	}
	defer soltar()

	// Raíz de lo que se descarga: un solo `tree` da lo que pesa por adelantado y confirma que la carpeta existe en ese @N.
	rootEntries, err := s.jd.Tree(ctx, p.JigdProject, rf.Tx, rel)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		if jigd.IsNotFound(err) || isInvalidArgument(err) {
			s.fail(w, r, http.StatusNotFound, "Esa carpeta no existe en @"+strconv.FormatUint(rf.Tx, 10), "Puede que se creara o se borrara en otro cambio. Descarga el proyecto entero o elige otra carpeta.")
			return
		}
		s.jigdFail(w, r, err)
		return
	}
	var wantBytes int64
	var wantFiles int
	for _, e := range rootEntries.Entries {
		switch e.Kind {
		case "dir":
			wantBytes += e.Size
			wantFiles += e.Files
		case "file":
			wantBytes += e.Size
			wantFiles++
		default:
			wantFiles++
		}
	}
	if wantBytes > maxBytes || wantFiles > maxFiles {
		s.descargaGrande(w, r, rf.Tx, rel, &errDescargaGrande{Bytes: wantBytes, Files: wantFiles}, maxBytes, maxFiles)
		return
	}
	wk := &descargaCaminante{jd: s.jd, project: p.JigdProject, tx: rf.Tx, sem: make(chan struct{}, descargaListaPar), maxFiles: int64(maxFiles), maxBytes: maxBytes}
	items, err := wk.recorre(ctx, rel, "", rootEntries.Entries)
	if err != nil {
		var big *errDescargaGrande
		switch {
		case ctx.Err() != nil:
		case errors.As(err, &big):
			s.descargaGrande(w, r, rf.Tx, rel, big, maxBytes, maxFiles)
		case jigd.IsNotFound(err):
			s.fail(w, r, http.StatusNotFound, "El proyecto cambió mientras se preparaba la descarga", "Vuelve a pedirla.")
		default:
			s.jigdFail(w, r, err)
		}
		return
	}

	nombre := descargaNombre(p.Slug, rel, mark, rf.Tx)
	h := w.Header()
	if format == "zip" {
		h.Set("Content-Type", "application/zip")
	} else {
		h.Set("Content-Type", "application/gzip")
	}
	h.Set("Content-Disposition", descargaDisposition(nombre+"."+format))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", cache)
	if !atTip {
		h.Set("ETag", etag)
	}
	if r.Method == http.MethodHead {
		return
	}
	mod := s.txTime(ctx, p, rf.Tx).UTC().Truncate(time.Second)
	var esc escritorDescarga
	if format == "zip" {
		esc = &escritorZip{zw: zip.NewWriter(w), mod: mod}
	} else {
		esc = nuevoEscritorTar(w, mod)
	}
	if err := s.escribeDescarga(ctx, p.JigdProject, rf.Tx, rel, nombre, items, esc); err != nil {
		if ctx.Err() == nil {
			slog.Error("descarga interrumpida", "proyecto", p.JigdProject, "tx", rf.Tx, "ruta", rel, "error", err)
		}
		// ya salieron cabeceras y parte del cuerpo: cortar la conexión es la única forma de que el cliente sepa que quedó incompleta
		panic(http.ErrAbortHandler)
	}
}

func descargaSimultDe(g *descargasPuerta) int { _, _, n := g.topes(); return n }

func isInvalidArgument(err error) bool {
	var je *jigd.Error
	return errors.As(err, &je) && je.Code == "InvalidArgument"
}

// descargaGrande explica el 413: qué pesa, cuál es el tope y qué hacer.
func (s *Server) descargaGrande(w http.ResponseWriter, r *http.Request, tx uint64, rel string, big *errDescargaGrande, maxBytes int64, maxFiles int) {
	what := "El código de @" + strconv.FormatUint(tx, 10)
	if rel != "" {
		what = "La carpeta " + rel + " en @" + strconv.FormatUint(tx, 10)
	}
	detail := what + " "
	if big.Bytes > 0 || big.Files > 0 {
		detail += "pesa " + humanSize(big.Bytes) + " en " + plural(big.Files, "archivo", "archivos") + ". "
	} else {
		detail += "es más grande de lo que se puede armar aquí. "
	}
	detail += "La descarga web tiene un tope de " + humanSize(maxBytes) + " y " + plural(maxFiles, "archivo", "archivos") + ". Descarga una carpeta más pequeña con el menú Descargar de esa carpeta, o trae el proyecto con la CLI de jig."
	s.fail(w, r, http.StatusRequestEntityTooLarge, "Es demasiado grande para descargarlo desde la web", detail)
}
