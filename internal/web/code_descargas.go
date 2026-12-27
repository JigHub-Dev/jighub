package web

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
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
	"golang.org/x/sync/singleflight"

	"jighub/internal/api"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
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
	descargaVentana   = 2         // tandas de archivos pequeños leídas por adelantado
	descargaPequeno   = 1 << 20   // hasta aquí un archivo se lee entero, en una tanda con otros
	descargaLectura   = 10 * time.Minute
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

	vuelo singleflight.Group // lo que dos descargas del mismo @N piden a la vez se lee una sola vez
}

// unaVez junta las lecturas iguales que están en marcha. La lectura no se corta si quien la empezó se va: la esperan otros.
func unaVez[T any](ctx context.Context, g *singleflight.Group, key string, fn func(context.Context) (T, error)) (T, error) {
	ch := g.DoChan(key, func() (out any, err error) {
		defer obs.Rescue("web.descarga", &err)
		own, cancel := context.WithTimeout(context.WithoutCancel(ctx), descargaLectura)
		defer cancel()
		return fn(own)
	})
	var zero T
	select {
	case r := <-ch:
		if r.Err != nil {
			return zero, r.Err
		}
		return r.Val.(T), nil
	case <-ctx.Done():
		return zero, ctx.Err()
	}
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
	Hash string // la huella de su contenido (la de `tree`), con la que se lee
}

// errDescargaGrande avisa que el contenido pasa un tope; con Bytes y Files en cero solo se sabe que lo pasó.
type errDescargaGrande struct {
	Bytes int64
	Files int
}

func (e *errDescargaGrande) Error() string { return "la descarga pasa el tope" } // idioma: no (error interno, va al registro)

// descargaCaminante lista el árbol de una carpeta de @N cuidando los topes. Los `tree` van en paralelo (acotados) y el orden de
// salida sigue siendo el de los nombres.
type descargaCaminante struct {
	jd       *jigd.Client
	ProjectV string `json:"-"`
	tx       uint64
	sem      chan struct{}
	files    atomic.Int64
	bytes    atomic.Int64
	vuelo    *singleflight.Group
	arbol    *arbolLeido // lo ya listado de @tx, que comparte con el conteo de lenguajes
	maxFiles int64
	maxBytes int64
}

func (c *descargaCaminante) tree(ctx context.Context, abs string) ([]jigd.TreeEntry, error) {
	if es, ok := c.arbol.carpeta(abs); ok {
		return es, ctx.Err()
	}
	select {
	case c.sem <- struct{}{}:
		defer func() { <-c.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	key := fmt.Sprintf("tree\x00%s\x00%s\x00%d\x00%s", c.ProjectV, jigd.TrunkOf(ctx), c.tx, abs)
	es, err := unaVez(ctx, c.vuelo, key, func(ctx context.Context) (entries []jigd.TreeEntry, err error) {
		err = jigd.Paced(ctx, func() error {
			tr, err := c.jd.Tree(ctx, c.ProjectV, c.tx, abs)
			entries = tr.Entries
			return err
		})
		return entries, err
	})
	if err == nil {
		c.arbol.apunta(abs, es)
	}
	return es, err
}

// recorre devuelve, en orden de nombre y de profundidad primero, todo lo que hay bajo una carpeta ya listada.
func (c *descargaCaminante) recorre(ctx context.Context, abs, rel string, entries []jigd.TreeEntry) ([]descargaItem, error) {
	entries = append([]jigd.TreeEntry(nil), entries...)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	out := make([][]descargaItem, len(entries))
	g, gctx := errgroup.WithContext(ctx)
	for i, e := range entries {
		if e.Name == "" || e.Name == "." || strings.ContainsAny(e.Name, "/\x00") || saleDeSuCarpeta(e.Name) {
			err := fmt.Errorf("jigd devolvió un nombre que no se puede archivar: %q", e.Name) // idioma: no (error interno, va al registro)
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
			if e.Hash == nil {
				err := fmt.Errorf("jigd no dio la huella de %s", path.Join(abs, e.Name)) // idioma: no (error interno, va al registro)
				g.Go(func() error { return err })
				break
			}
			out[i] = []descargaItem{{Rel: erel, Kind: e.Kind, Size: size, Exec: exec, Hash: *e.Hash}}
		default:
			err := fmt.Errorf("jigd devolvió una entrada de tipo %q en %s", e.Kind, path.Join(abs, e.Name)) // idioma: no (error interno, va al registro)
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
		return fmt.Errorf("%s: jigd entregó %d bytes y el árbol decía %d", name, n, size) // idioma: no (error interno, va al registro)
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
		return fmt.Errorf("%s: jigd entregó %d bytes y el árbol decía %d", name, n, size) // idioma: no (error interno, va al registro)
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

// adelanto es una tanda de archivos pequeños y enlaces leída mientras se escribe lo anterior.
type adelanto struct {
	done  chan struct{}
	n     int               // cuántos items la usan
	blobs map[string][]byte // contenido por huella
	err   error
}

// quiereAdelanto dice si un item se lee por tandas: los enlaces (su destino) y los archivos pequeños.
func quiereAdelanto(it descargaItem) bool {
	return it.Kind == "symlink" || (it.Kind == "file" && it.Size <= descargaPequeno)
}

// tandas parte lo que se lee por adelantado, en el orden de salida, en lo que cabe en una llamada.
func tandas(items []descargaItem) [][]descargaItem {
	var out [][]descargaItem
	var cur []descargaItem
	var size int64
	for _, it := range items {
		if !quiereAdelanto(it) {
			continue
		}
		if len(cur) == jigd.BlobsPerCall || len(cur) > 0 && size+it.Size > jigd.BlobsBytesPerCall {
			out, cur, size = append(out, cur), nil, 0
		}
		cur, size = append(cur, it), size+it.Size
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// escribeDescarga recorre los items en orden y los pasa al escritor. Los archivos pequeños y los enlaces se leen por tandas,
// hasta descargaVentana por adelantado; los grandes se entregan en flujo, por trozos.
func (s *Server) escribeDescarga(ctx context.Context, project string, tx uint64, root string, prefix string, items []descargaItem, esc escritorDescarga) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	futs := make(chan *adelanto, descargaVentana) // en el mismo orden que los items
	go func() {
		defer close(futs)
		for _, batch := range tandas(items) {
			f := &adelanto{done: make(chan struct{}), n: len(batch)}
			select {
			case futs <- f:
			case <-ctx.Done():
				return
			}
			go func() {
				defer close(f.done)
				defer obs.Rescue("web.descarga", &f.err)
				hashes := make([]string, len(batch))
				for i, it := range batch {
					hashes[i] = it.Hash
				}
				key := fmt.Sprintf("blobs\x00%s\x00%s\x00%d\x00%x", project, jigd.TrunkOf(ctx), tx, sha256.Sum256([]byte(strings.Join(hashes, " "))))
				f.blobs, f.err = unaVez(ctx, &s.descargas.vuelo, key, func(ctx context.Context) (map[string][]byte, error) {
					return s.jd.Blobs(ctx, project, tx, hashes)
				})
			}()
		}
	}()
	if err := esc.Dir(prefix); err != nil {
		return err
	}
	var f *adelanto
	left := 0 // items de f que faltan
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
			if err := jigd.Turn(ctx); err != nil {
				return err
			}
			if err := esc.File(name, it.Size, it.Exec, func(w io.Writer) (int64, error) {
				return s.jd.StreamContent(ctx, project, tx, path.Join(root, it.Rel), w)
			}); err != nil {
				return fmt.Errorf("%s: %w", it.Rel, err)
			}
			continue
		}
		if left == 0 {
			select {
			case f = <-futs:
			case <-ctx.Done():
				return ctx.Err()
			}
			if f == nil {
				return context.Cause(ctx)
			}
			left = f.n
			select {
			case <-f.done:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		left--
		if f.err != nil {
			return fmt.Errorf("%s: %w", it.Rel, f.err)
		}
		data, ok := f.blobs[it.Hash]
		if !ok {
			return fmt.Errorf("%s: jigd no dio su contenido", it.Rel) // idioma: no (error interno, va al registro)
		}
		if it.Kind == "symlink" {
			if len(data) == 0 {
				return fmt.Errorf("%s: jigd no dio el destino del enlace", it.Rel) // idioma: no (error interno, va al registro)
			}
			if err := esc.Symlink(name, string(data)); err != nil {
				return err
			}
			continue
		}
		if err := esc.File(name, it.Size, it.Exec, func(w io.Writer) (int64, error) { return io.Copy(w, bytes.NewReader(data)) }); err != nil {
			return fmt.Errorf("%s: %w", it.Rel, err)
		}
	}
	return esc.Close()
}

var errNoDownloadTrunk = errors.New("el tronco no existe") // idioma: no (error interno, va al registro)

// downloadTip es la punta del tronco que se descarga; trunk "" es principal.
func (s *Server) downloadTip(ctx context.Context, p store.Project, trunk string) (uint64, error) {
	if trunk == "" {
		st, err := s.loadStatus(ctx, p)
		return st.Tip, err
	}
	info, found, err := s.trunkInfo(ctx, p, trunk)
	if err == nil && !found {
		err = errNoDownloadTrunk
	}
	return info.Tip, err
}

// txTime es la hora de entrada de @tx: la del índice del tronco (que es el de principal), o la de `show`.
func (s *Server) txTime(ctx context.Context, p store.Project, tx uint64) time.Time {
	if jigd.TrunkOf(ctx) == "" {
		if recs, err := s.records(ctx, p, []int64{int64(tx)}); err == nil {
			if r, ok := recs[int64(tx)]; ok && r.LandedAt.Valid {
				return r.LandedAt.Time
			}
		}
	}
	if sh, err := memo(s.cache, fmt.Sprintf("show:%s:%d", s.ambito(ctx, p), tx), forever, func() (jigd.Show, error) {
		return s.jd.Show(ctx, p.JigdProject, tx)
	}); err == nil && sh.TimeUnixMs > 0 {
		return time.UnixMilli(sh.TimeUnixMs)
	}
	return time.Unix(0, 0)
}

// yaEntro dice si @tx entró aunque la punta guardada unos segundos aún no llegue: una CI pide el código en cuanto le llega el
// aviso del cambio.
func (s *Server) yaEntro(ctx context.Context, p store.Project, tx uint64) bool {
	f, err := s.jd.Folders(ctx, p.JigdProject)
	return err == nil && tx <= f.Tip
}

// ---------- la ruta ----------

// codeDownload sirve /descargar/@N.{tar.gz,zip}, /descargar/punta.{tar.gz,zip} y /descargar/<marcador>.{tar.gz,zip}, con
// ?ruta=carpeta.
func (s *Server) codeDownload(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	file := r.PathValue("file")
	if t := s.otroTronco(r, ref.Project, strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(file, ".sha256"), ".zip"), ".tar.gz")); t != "" {
		// se pide como `v1@12.zip` o como `@12.zip?tronco=v1`; lo demás se lee con el tronco en el contexto
		if rest, ok := strings.CutPrefix(file, t+"@"); ok {
			file = "@" + rest
			if format, tip := strings.CutPrefix(file, "@tip."); tip {
				file = "punta." + format
			}
		}
		r = r.WithContext(jigd.WithTrunk(r.Context(), t))
	}
	s.sirveDescarga(w, r, ref.Project, u, file, r.URL.Query().Get("ruta"), api.ArchiveReply{
		Stream: func() http.ResponseWriter { return w },
		Refuse: func(status int, head, detail string) {
			if head == "" {
				s.notFound(w, r)
				return
			}
			s.fail(w, r, status, head, detail)
		},
		Fail: func(err error) { s.jigdFail(w, r, err) },
	})
}

// archiveTools es lo que la API usa para `GET …/archive/{archive}`: el mismo armado, con los mismos topes y puestos.
func (s *Server) archiveTools() api.ArchiveTools {
	serve := func(w http.ResponseWriter, r *http.Request, p store.Project, u *store.User, file, ruta string, no api.ArchiveReply) {
		// Lo que recibe un programa va en español.
		s.sirveDescarga(w, r.WithContext(idioma.Con(r.Context(), string(idioma.ES))), p, u, file, ruta, no)
	}
	return api.ArchiveTools{Serve: serve, Raw: s.sirveCrudo}
}

// sirveDescarga arma y envía `file` (un nombre de /descargar/) de la carpeta ruta: lo común del botón Descargar y de la API.
// No mira permisos: quien llama ya comprobó que u (nil, un visitante) puede leer p. Un @N y un marcador fijo son inmutables; la
// punta no se guarda y un marcador móvil se revalida cada vez. Las cabeceras van en w; el cuerpo, en lo que dé no.Stream.
func (s *Server) sirveDescarga(w http.ResponseWriter, r *http.Request, p store.Project, u *store.User, file, ruta string, no api.ArchiveReply) {
	ctx := r.Context()
	// Con «.sha256» detrás se contesta la suma del archivo que se armaría, con los mismos topes y puestos.
	file, soloSuma := strings.CutSuffix(file, ".sha256")
	tx, marker, format, ok := parseDescarga(file)
	if !ok {
		no.Refuse(http.StatusNotFound, "", "")
		return
	}
	rel, err := cleanPath(ruta)
	if err != nil {
		no.Refuse(http.StatusNotFound, "", "")
		return
	}
	atTip := marker == "punta"
	trunk := jigd.TrunkOf(ctx) // "" es principal
	if trunk != "" && marker != "" && !atTip {
		no.Refuse(http.StatusNotFound, textos.EntregaAMarcadoresPrincipal.T(ctx), textos.EntregaAEnTroncoDescarga.T(ctx, trunk))
		return
	}
	cache := cacheSoloPublico(p, cacheInmutable)
	var rf vbase.RefInfo
	mark := "" // el marcador que va en el nombre del archivo
	if marker != "" && !atTip {
		m, names, found, err := s.findMarker(ctx, p, marker)
		if err != nil {
			no.Fail(err)
			return
		}
		if !found {
			head, detail := marcadorAusenteIn(r.Context(), marker, names)
			no.Refuse(http.StatusNotFound, head, detail)
			return
		}
		rf, mark = vbase.RefInfo{Tx: m.Tx}, m.Name // jig garantiza que ese @N existe
		if m.Kind != "fixed" {
			cache = "private, no-cache"
		}
	} else {
		tip, err := s.downloadTip(ctx, p, trunk)
		if errors.Is(err, errNoDownloadTrunk) {
			no.Refuse(http.StatusNotFound, textos.EntregaATroncoNoExiste.T(ctx), textos.EntregaANoHayTronco.T(ctx, trunk))
			return
		}
		if err != nil {
			no.Fail(err)
			return
		}
		switch {
		case atTip:
			rf, cache = vbase.RefInfo{Tx: tip}, "no-store"
		case tx > tip && (trunk != "" || !s.yaEntro(ctx, p, tx)):
			no.Refuse(http.StatusNotFound, textos.EntregaAArrobaNoExiste.T(ctx, tx), textos.EntregaAElTroncoVaEnMismo.T(ctx, tip)+textos.EntregaAEligeEntre.T(ctx, tip))
			return
		default:
			rf = vbase.RefInfo{Tx: tx}
		}
	}
	maxBytes, maxFiles, _ := s.descargas.topes()

	// El etag no depende del contenido, solo de qué se pide: un @N no cambia nunca.
	formatTag := format
	if soloSuma {
		formatTag += ".sha256"
	}
	etag := fmt.Sprintf(`W/"descarga-%s-%d-%s-%s"`, mark+trunk, rf.Tx, formatTag, strings.ReplaceAll(rel, `"`, ""))
	if !atTip && r.Header.Get("If-None-Match") == etag {
		w.Header().Set("Cache-Control", cache)
		w.Header().Set("ETag", etag)
		no.Stream().WriteHeader(http.StatusNotModified)
		return
	}

	cargo, quien, anonimo := cargoDescarga(ctx, u)
	if !s.descargas.entrarPersona(quien, anonimo) {
		obs.CountRateLimited(obs.LimiterDescargas)
		w.Header().Set("Retry-After", strconv.Itoa(descargaReintento))
		person, anonymous := s.descargas.cupos()
		limit := textos.EntregaAVezPorPersona.T(ctx, person)
		if anonimo && anonymous > 0 {
			limit += textos.EntregaAYSinCuenta.T(ctx, anonymous)
		}
		no.Refuse(http.StatusTooManyRequests, textos.EntregaAMuchasDescargas.T(ctx), limit+textos.EntregaAEsperaTermine.T(ctx))
		return
	}
	defer s.descargas.salirPersona(quien, anonimo)
	if !s.descargas.entrar(p.ID) {
		obs.CountRateLimited(obs.LimiterDescargas)
		w.Header().Set("Retry-After", strconv.Itoa(descargaReintento))
		no.Refuse(http.StatusTooManyRequests, textos.EntregaAMuchasDescargas.T(ctx), textos.EntregaAVezPorProyecto.T(ctx, descargaSimultDe(&s.descargas)))
		return
	}
	defer s.descargas.salir(p.ID)
	// La memoria se aparta con el puesto ya tomado y solo mientras se arma y se envía: son los búferes, no el archivo entero.
	_, soltar, err := tope.Heavy.Reserve(cargo, capped(downloadMemory))
	if err != nil {
		if ctx.Err() == nil {
			no.Fail(err)
		}
		return
	}
	defer soltar()

	// Raíz de lo que se descarga: un solo `tree` da lo que pesa por adelantado y confirma que la carpeta existe en ese @N.
	leido := s.arbolLeido(ctx, p, rf.Tx)
	raiz, ya := leido.carpeta(rel)
	if !ya {
		tr, err := s.jd.Tree(ctx, p.JigdProject, rf.Tx, rel)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			if jigd.IsNotFound(err) || isInvalidArgument(err) {
				no.Refuse(http.StatusNotFound, textos.EntregaACarpetaNoExiste.T(ctx, rf.Tx), textos.EntregaACarpetaOtroCambio.T(ctx))
				return
			}
			no.Fail(err)
			return
		}
		raiz = tr.Entries
		leido.apunta(rel, raiz)
	}
	var wantBytes int64
	var wantFiles int
	for _, e := range raiz {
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
		descargaGrande(ctx, no, rf.Tx, rel, &errDescargaGrande{Bytes: wantBytes, Files: wantFiles}, maxBytes, maxFiles)
		return
	}
	slug := p.Slug
	if trunk != "" {
		slug += "-" + strings.ReplaceAll(trunk, "/", "-")
	}
	nombre := descargaNombre(slug, rel, mark, rf.Tx)
	// Con la raíz ya se sabe que la carpeta existe y que cabe: las cabeceras no piden recorrer lo demás.
	if r.Method == http.MethodHead {
		h := w.Header()
		cabecerasDescarga(h, soloSuma, format, nombre, cache, etag, atTip)
		if soloSuma { // la suma no cambia el largo de la línea
			h.Set("Content-Length", strconv.Itoa(len(api.SumLine(make([]byte, sha256.Size), nombre+"."+format))))
		}
		no.Stream()
		return
	}
	wk := &descargaCaminante{jd: s.jd, ProjectV: p.JigdProject, tx: rf.Tx, sem: make(chan struct{}, descargaListaPar), vuelo: &s.descargas.vuelo, arbol: leido, maxFiles: int64(maxFiles), maxBytes: maxBytes}
	items, err := wk.recorre(ctx, rel, "", raiz)
	leido.guarda() // antes de enviar: el envío puede durar minutos
	if err != nil {
		var big *errDescargaGrande
		switch {
		case ctx.Err() != nil:
		case errors.As(err, &big):
			descargaGrande(ctx, no, rf.Tx, rel, big, maxBytes, maxFiles)
		case jigd.IsNotFound(err):
			no.Refuse(http.StatusNotFound, textos.EntregaAProyectoCambio.T(ctx), textos.EntregaAVuelveAPedir.T(ctx))
		default:
			no.Fail(err)
		}
		return
	}

	h := w.Header()
	if soloSuma {
		sum := sha256.New()
		mod := s.txTime(ctx, p, rf.Tx).UTC().Truncate(time.Second)
		if err := s.escribeDescarga(ctx, p.JigdProject, rf.Tx, rel, nombre, items, nuevoEscritor(format, sum, mod)); err != nil {
			if ctx.Err() == nil {
				no.Fail(err) // no salió nada todavía
			}
			return
		}
		cabecerasDescarga(h, soloSuma, format, nombre, cache, etag, atTip)
		_, _ = io.WriteString(no.Stream(), api.SumLine(sum.Sum(nil), nombre+"."+format))
		return
	}
	cabecerasDescarga(h, soloSuma, format, nombre, cache, etag, atTip)
	out := no.Stream()
	mod := s.txTime(ctx, p, rf.Tx).UTC().Truncate(time.Second)
	if err := s.escribeDescarga(ctx, p.JigdProject, rf.Tx, rel, nombre, items, nuevoEscritor(format, out, mod)); err != nil {
		if ctx.Err() == nil {
			slog.Error("descarga interrumpida", "proyecto", p.JigdProject, "tx", rf.Tx, "ruta", rel, "error", err)
		}
		// ya salieron cabeceras y parte del cuerpo: cortar la conexión es la única forma de que el cliente sepa que quedó incompleta
		panic(http.ErrAbortHandler)
	}
}

// cabecerasDescarga son las de la respuesta que sale bien, iguales con GET y con HEAD.
func cabecerasDescarga(h http.Header, soloSuma bool, format, nombre, cache, etag string, atTip bool) {
	switch {
	case soloSuma:
		h.Set("Content-Type", "text/plain; charset=utf-8")
	case format == "zip":
		h.Set("Content-Type", "application/zip")
	default:
		h.Set("Content-Type", "application/gzip")
	}
	if !soloSuma {
		h.Set("Content-Disposition", descargaDisposition(nombre+"."+format))
		h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	}
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", cache)
	if !atTip {
		h.Set("ETag", etag)
	}
}

// nuevoEscritor es el del formato pedido: lo que se envía y lo que se suma salen del mismo.
func nuevoEscritor(format string, w io.Writer, mod time.Time) escritorDescarga {
	if format == "zip" {
		return &escritorZip{zw: zip.NewWriter(w), mod: mod}
	}
	return nuevoEscritorTar(w, mod)
}

func descargaSimultDe(g *descargasPuerta) int { _, _, n := g.topes(); return n }

func isInvalidArgument(err error) bool {
	var je *jigd.Error
	return errors.As(err, &je) && je.Code == "InvalidArgument"
}

// descargaGrande explica el 413: qué pesa, cuál es el tope y qué hacer.
func descargaGrande(ctx context.Context, no api.ArchiveReply, tx uint64, rel string, big *errDescargaGrande, maxBytes int64, maxFiles int) {
	detail := textos.EntregaAElCodigoDe.T(ctx, tx)
	if rel != "" {
		detail = textos.EntregaALaCarpetaEn.T(ctx, rel, tx)
	}
	if big.Bytes > 0 || big.Files > 0 {
		detail += textos.EntregaAPesaEn.T(ctx, idioma.Tamano(ctx, big.Bytes), textos.EntregaAArchivosN.T(ctx, big.Files))
	} else {
		detail += textos.EntregaAMasGrande.T(ctx)
	}
	detail += textos.EntregaATopeDescarga.T(ctx, idioma.Tamano(ctx, maxBytes), textos.EntregaAArchivosN.T(ctx, maxFiles))
	no.Refuse(http.StatusRequestEntityTooLarge, textos.EntregaADemasiadoGrande.T(ctx), detail)
}

// sirveCrudo manda por trozos el archivo que la API no junta en memoria (GET …/file?format=raw), con los puestos y la memoria de
// «Ver en bruto».
func (s *Server) sirveCrudo(w http.ResponseWriter, r *http.Request, p store.Project, tx uint64, rel string, no api.ArchiveReply) {
	f, info, release, err := s.openRaw(r.Context(), r, p, tx, rel, true)
	if err != nil {
		no.Fail(err)
		return
	}
	defer release()
	defer f.Close()
	if r.URL.Query().Get("format") == "sha256" {
		line, err := lineaDeSuma(f, path.Base(rel))
		if err != nil {
			no.Fail(err)
			return
		}
		out := no.Stream()
		out.Header().Set("X-Jig-Tx", strconv.FormatUint(info.Tx, 10))
		enviaSuma(out, r, info.Hash, "private, no-store", line)
		return
	}
	out := no.Stream()
	h := out.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(rel)})) // y con él, el plazo que se renueva
	h.Set("Cache-Control", "private, no-store")                                                                     // si se corta a medias, que nadie lo haya guardado
	h.Set("ETag", `"`+info.Hash+`"`)                                                                                // con If-None-Match, serveRaw contesta 304; quien llama ya miró el permiso
	h.Set("X-Jig-Tx", strconv.FormatUint(info.Tx, 10))
	serveRaw(out, r, path.Base(rel), f)
}
