package web

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"jighub/internal/codesearch"
	"jighub/internal/geojson"
	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/openapi"
	"jighub/internal/stl"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
	"jighub/internal/web/vistas/vtrabajo"
)

// Lo que aparta en tope.Heavy cada ruta pesada antes de atenderla: el pico que se le calcula, no el tamaño de la respuesta.
const (
	compareMemory  = 32 << 20                   // el diff entero de un rango, en JSON y en HTML
	searchMemory   = codesearch.MemoryPerSearch // recorrer la foto del código, ponerla al día si toca y buscar en ella
	downloadMemory = 32 << 20                   // zip o tar.gz: el archivo que se está comprimiendo y sus búferes
	exportMemory   = 96 << 20                   // todos los datos de la cuenta en un JSON
)

// searchPageMemory es lo que se queda apartado mientras se pinta y se envía un resultado, ya sin hueco: se suma a lo de las
// búsquedas en marcha (codesearch.MemoryAll como mucho) y puede haber varias páginas pintándose. Alcanza porque las líneas de
// una página no pasan de textPageBytes.
const searchPageMemory = 8 << 20

// Las vistas de archivo que arman la página entera a partir del contenido. La tabla: las copias de la lectura, las celdas
// leídas, la página de filas y su HTML. El cuaderno: lo mismo con las celdas decodificadas, las imágenes y hasta
// maxNotebookHTML de marcado.
func tableMemory(size int64) int64 { return capped(8<<20 + 48*min(max(size, 0), vbase.MaxViewBytes)) }

func notebookMemory(size int64) int64 {
	return capped(8<<20 + 12*min(max(size, 0), vcodigo.MaxNotebookBytes))
}

// El mapa: las copias por nivel del GeoJSON, los vértices, los trazos, las propiedades y el HTML.
func geoMemory(size int64) int64 { return capped(16<<20 + 12*min(max(size, 0), geojson.MaxBytes)) }

// fileViewMemory es lo que hay que apartar antes de leer el archivo rel para su vista; 0 si no la tiene o no llegará a leerlo.
func fileViewMemory(rel string, info jigd.CatInfo, source bool) int64 {
	if source || info.Target != "" || info.Kind == "symlink" || info.Kind == "link" {
		return 0
	}
	if openapi.Name(rel) && info.Size <= openapi.MaxBytes {
		return capped(16<<20 + 32*max(info.Size, 0)) // el árbol del YAML o del JSON entero
	}
	switch strings.ToLower(path.Ext(rel)) {
	case ".csv", ".tsv":
		return tableMemory(info.Size)
	case ".ipynb":
		if info.Size <= vcodigo.MaxNotebookBytes {
			return notebookMemory(info.Size)
		}
	case ".stl":
		if info.Size <= stl.MaxBytes {
			return geoMemory(info.Size)
		}
	case ".geojson", ".topojson":
		if info.Size <= geojson.MaxBytes {
			return geoMemory(info.Size)
		}
	}
	if vcodigo.ArchiveFormat(rel) != "" && info.Size <= vbase.MaxArchiveBytes {
		return capped(16<<20 + 8*max(info.Size, 0))
	}
	return 0
}

// capped deja lo que se pide dentro del fondo de las peticiones: una ruta nunca es «demasiado grande».
func capped(n int64) int64 { return min(n, tope.Heavy.Max()) }

// editorMemory: el formulario grande del editor, decodificado y convertido en el cambio. n es su Content-Length (-1 si no se sabe).
func editorMemory(n int64) int64 {
	if n < 0 || n > vcodigo.MaxEditBody {
		n = vcodigo.MaxEditBody
	}
	return capped(32<<20 + 10*n)
}

// memoryWeights son las rutas pesadas de la web con lo menos y lo más que aparta cada una (pesos_test.go).
func memoryWeights() []tope.Weight {
	big := gestionSnap{Files: []vcodigo.GestionFile{{Size: 1 << 30}}}
	return []tope.Weight{
		{Name: "comparar", Min: capped(compareMemory), Max: capped(compareMemory)},                        // idioma: no
		{Name: "comparar por celdas", Min: capped(cellsMemory), Max: capped(cellsMemory)},                 // idioma: no
		{Name: "resumen de revisión", Min: capped(reviewSummaryMemory), Max: capped(reviewSummaryMemory)}, // idioma: no
		{Name: "historia de líneas", Min: capped(lineHistoryMemory), Max: capped(lineHistoryMemory)},      // idioma: no
		{Name: "texto en la historia", Min: capped(textHistoryMemory), Max: capped(textHistoryMemory)},    // idioma: no
		{Name: "símbolos", Min: capped(symbolsMemory), Max: capped(symbolsMemory)},                        // idioma: no
		{Name: "buscar", Min: capped(searchMemory), Max: capped(searchMemory)},                            // idioma: no
		{Name: "zip y tar.gz", Min: capped(downloadMemory), Max: capped(downloadMemory)},                  // idioma: no
		{Name: "descargar mis datos", Min: capped(exportMemory), Max: capped(exportMemory)},               // idioma: no
		{Name: "subir una carpeta", Min: uploadMemory(0), Max: uploadMemory(-1)},                          // idioma: no
		{Name: "editor", Min: editorMemory(vcodigo.EditBigBody), Max: editorMemory(-1)},                   // idioma: no
		{Name: "mover o renombrar", Min: moveMemory(gestionSnap{}), Max: moveMemory(big)},                 // idioma: no
		{Name: "dependencias y SBOM", Min: capped(vcodigo.DepsMemory), Max: capped(vcodigo.DepsMemory)},   // idioma: no
		{Name: "pintar un README", Min: readmeMemory(nil), Max: readmeMemory(make([]byte, 1<<20))},        // idioma: no
		{Name: "archivo tal cual", Min: rawMemory(0), Max: rawMemory(1 << 30)},                            // idioma: no
		{Name: "índice de npm", Min: packumentWeight(0), Max: packumentWeight(1 << 30)},                   // idioma: no
		{Name: "ver una tabla", Min: tableMemory(0), Max: tableMemory(vbase.MaxViewBytes)},                // idioma: no
		{Name: "ver un cuaderno", Min: notebookMemory(0), Max: notebookMemory(vcodigo.MaxNotebookBytes)},  // idioma: no
	}
}

// moveMemory: el contenido de lo que se mueve está en memoria varias veces (leído, codificado para jig y revisado).
func moveMemory(g gestionSnap) int64 {
	var n int64
	for _, f := range g.Files {
		n += f.Size
	}
	return capped(32<<20 + 10*n)
}

func fixed(n int64) func(*http.Request) int64 { return func(*http.Request) int64 { return n } }

// readmeMemory: el árbol del markdown y su limpieza pesan muchas veces lo que el texto.
func readmeMemory(src []byte) int64 { return capped(4<<20 + 60*int64(len(src))) }

// uploadMemory: el formulario de subida pasa a disco a partir de cierto tamaño, así que la memoria no crece con todo el cuerpo.
// Cubre también lo que pida después la propuesta que se cree (dentro ya no se vuelve a pedir). body es su tamaño (-1 si no se
// sabe).
func uploadMemory(body int64) int64 {
	if body < 0 || body > 32<<20 {
		body = 32 << 20
	}
	return capped(32<<20 + 5*body/2)
}

// rawMemory: un archivo tal cual llega de jig por trozos, así que se aparta el pico de uno (la línea de JSON, sus copias y los
// bytes ya decodificados), no el archivo. Uno pequeño pide poco: una página puede traer muchas imágenes a la vez.
func rawMemory(size int64) int64 { return capped(64<<10 + 8*min(max(size, 0), jigd.StreamChunk)) }

// Quien baja despacio retiene su reserva hasta el final. Sin cuenta, de archivos de más de rawBig solo van rawAnonEach a la vez
// por dirección (tope.Who), para que una sola no llene el fondo de los visitantes. Quien espera hueco no tiene memoria apartada.
const (
	rawBig      = 256 << 10
	rawAnonEach = 3
)

// Sin tope común: de la memoria de todos se ocupa tope.Heavy. La espera es larga porque no cuesta memoria y una página con muchas
// imágenes y un enlace lento las pide todas a la vez; pasada, 503.
var rawAnon = tope.New(1<<20, rawAnonEach, 30*time.Second)

// bodyless dice si la respuesta no llevará el archivo: un HEAD, o un 304 porque quien pide ya lo tiene. tagged es que la
// respuesta lleva el hash como ETag (sin él no hay 304); W/ es el que pone la compresión.
func bodyless(r *http.Request, hash string, tagged bool) bool {
	return r.Method == http.MethodHead || tagged && strings.TrimPrefix(r.Header.Get("If-None-Match"), "W/") == `"`+hash+`"`
}

// rawSlot toma el hueco de quien baja sin cuenta un archivo grande; a los demás no les pide nada. release se llama si no hay error.
func rawSlot(ctx context.Context, size int64) (release func(), err error) {
	if _, _, anon := tope.Who(ctx); !anon || size <= rawBig {
		return func() {}, nil
	}
	release, ok := rawAnon.Acquire(ctx)
	if !ok {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		return nil, &tope.MemoryError{} // 503 con Retry-After, como cuando no hay memoria
	}
	return release, nil
}

// openRaw aparta lo que cuesta servir un archivo y lo abre. Sin error, release se llama al acabar de enviarlo.
// Lo que no lleva cuerpo (bodyless) no toma hueco.
func (s *Server) openRaw(ctx context.Context, r *http.Request, p store.Project, tx uint64, rel string, tagged bool) (jigd.ReadSeekCloser, jigd.CatInfo, func(), error) {
	info, err := s.catMemo(ctx, p, tx, rel)
	if err != nil {
		return nil, info, nil, err
	}
	size := info.Size
	if bodyless(r, info.Hash, tagged) {
		size = 0
	}
	slot, err := rawSlot(ctx, size)
	if err != nil {
		return nil, info, nil, err
	}
	release, handed := slot, false
	defer func() {
		if !handed { // un error o un pánico: aquí se suelta; si no, lo suelta quien llama
			release()
		}
	}()
	ctx, free, err := tope.Heavy.Reserve(ctx, rawMemory(info.Size))
	if err != nil {
		return nil, info, nil, err
	}
	release = func() { free(); slot() }
	f, info, err := s.jd.OpenContent(ctx, p.JigdProject, tx, rel)
	if err != nil {
		return nil, info, nil, err
	}
	handed = true
	return f, info, release, nil
}

// serveRaw es http.ServeContent para un archivo que llega por trozos. Una petición de varios tramos recibe el archivo entero: miles
// de tramos alternos pedirían a jig un trozo cada uno. Y si un trozo no llega, corta la conexión: ServeContent se calla el fallo y
// lo ya mandado pasaría por el archivo entero.
func serveRaw(w http.ResponseWriter, r *http.Request, name string, f jigd.ReadSeekCloser) {
	if strings.Contains(r.Header.Get("Range"), ",") {
		r.Header.Del("Range")
	}
	src := &failingReader{ReadSeeker: f}
	http.ServeContent(w, r, name, time.Time{}, src)
	if src.err != nil {
		slog.WarnContext(r.Context(), "archivo cortado a medias", "ruta", r.URL.Path, "error", src.err)
		panic(http.ErrAbortHandler) // como una descarga a medias (code_descargas.go)
	}
}

// failingReader anota el fallo de lectura que quien lee no devuelve.
type failingReader struct {
	io.ReadSeeker
	err error
}

func (r *failingReader) Read(p []byte) (int, error) {
	n, err := r.ReadSeeker.Read(p)
	if err != nil && err != io.EOF {
		r.err = err
	}
	return n, err
}

// heavy aparta memoria antes de atender una ruta pesada. Sin sitio contesta 503 con Retry-After (o 413 si no cabrá nunca).
func (s *Server) heavy(weight func(*http.Request) int64, next http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, release, err := tope.Heavy.Reserve(r.Context(), capped(weight(r))) // una ruta nunca es «demasiado grande»
		if err != nil {
			codesearch.Leave(r.Context()) // en /buscar, quien lea despacio el 503 no retiene el hueco de búsqueda
			if r.Context().Err() == nil {
				s.jigdFail(w, r, err)
			}
			return
		}
		defer release()
		next.ServeHTTP(w, r.WithContext(ctx))
	}
}

// visitorTurn pone en cola las lecturas caras sin sesión de una misma dirección (tope.VisitorRead). Va por fuera de heavy: quien
// espera turno no tiene memoria apartada.
func (s *Server) visitorTurn(next http.Handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		release, ok := tope.VisitorRead(r.Context())
		if !ok {
			if r.Context().Err() == nil {
				obs.CountRateLimited(obs.LimiterGlobal)
				w.Header().Set("Retry-After", "5")
				s.fail(w, r, http.StatusTooManyRequests, textos.ProyectoVariosDemasiadasLecturas.T(r.Context()), textos.ProyectoVariosSinSesionSeAtienden.T(r.Context(), tope.VisitorReadsPerOrigin)) // idioma: no
			}
			return
		}
		defer release()
		next.ServeHTTP(w, r)
	}
}

// searchGate es heavy para /buscar: la búsqueda de texto espera su hueco antes de apartar memoria, no con ella apartada. Quien
// no lo consigue recibe la página que lo dice, sin apartar nada. El formulario sin texto no busca y no aparta.
func (s *Server) searchGate(next http.Handler) http.HandlerFunc {
	heavy := s.heavy(fixed(searchMemory), next)
	return func(w http.ResponseWriter, r *http.Request) {
		if !textMode(r) {
			heavy(w, r)
			return
		}
		if strings.TrimSpace(r.URL.Query().Get("q")) == "" {
			next.ServeHTTP(w, r)
			return
		}
		if _, _, anon := tope.Who(r.Context()); anon {
			s.visitorSearch(w, r, next)
			return
		}
		accountSearch(w, r, next, heavy)
	}
}

// textGate es searchGate para las páginas que filtran por texto recorriendo conversaciones y wikis (la búsqueda global, las
// discusiones y la wiki de un proyecto): sin sesión y con ?q= hacen la misma cola; con cuenta, o sin texto, pasan como estaban.
func (s *Server) textGate(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, _, anon := tope.Who(r.Context()); !anon || strings.TrimSpace(r.URL.Query().Get("q")) == "" {
			next(w, r)
			return
		}
		s.visitorSearch(w, r, next)
	}
}

// accountSearch es el hueco de búsqueda de una cuenta: primero el hueco y después la memoria.
func accountSearch(w http.ResponseWriter, r *http.Request, next, heavy http.Handler) {
	ctx := codesearch.Enter(r.Context())
	defer codesearch.Leave(ctx)
	switch {
	case r.Context().Err() != nil: // quien pedía se fue
	case codesearch.Refused(ctx) != nil:
		next.ServeHTTP(w, r.WithContext(ctx))
	default:
		heavy.ServeHTTP(w, r.WithContext(ctx))
	}
}

// globalCodeGate es searchGate para /buscar/codigo: gasta lo mismo que una búsqueda de texto. Sin consulta no busca ni aparta, y
// sin sesión no se busca (la página manda a entrar).
func (s *Server) globalCodeGate(next http.Handler) http.HandlerFunc {
	heavy := s.heavy(fixed(searchMemory), next)
	return func(w http.ResponseWriter, r *http.Request) {
		if _, _, anon := tope.Who(r.Context()); anon || strings.TrimSpace(r.URL.Query().Get("q")) == "" {
			next.ServeHTTP(w, r)
			return
		}
		accountSearch(w, r, next, heavy)
	}
}

// visitorSearch es searchGate sin sesión: la búsqueda hace cola (codesearch.EnterWithin) y solo si no llega a tiempo recibe
// un 503 que ofrece entrar. El sondeo de una búsqueda no acaba en ese 503: recibe otro sondeo.
func (s *Server) visitorSearch(w http.ResponseWriter, r *http.Request, next http.Handler) {
	until := time.Now().Add(codesearch.VisitorWait)
	ctx := codesearch.EnterWithin(r.Context(), codesearch.VisitorWait)
	defer codesearch.Leave(ctx)
	err := codesearch.Refused(ctx)
	if err == nil {
		var release func()
		// La que acaba de dejar el turno puede estar aún soltando su memoria: al menos un segundo.
		wait := max(time.Until(until), time.Second)
		if ctx, release, err = tope.Heavy.ReserveWithin(tope.ForSearch(ctx), capped(searchMemory), wait); err == nil {
			defer release()
		}
	}
	var mem *tope.MemoryError
	switch {
	case r.Context().Err() != nil: // quien pedía se fue
	case errors.Is(err, codesearch.ErrBusy) || errors.As(err, &mem):
		codesearch.Leave(ctx) // quien lea despacio el aviso no retiene turno ni hueco
		hx := r.Header.Get("HX-Request") == "true"
		if hx && r.URL.Query().Get("parcial") == "1" {
			s.render(w, r, http.StatusOK, vcodigo.TextPollAgain(r.URL.RequestURI()))
			return
		}
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(codesearch.VisitorWait/time.Second))))
		// htmx no pinta un 503 (solo avisaría), así que una navegación va a la dirección pedida, que hace cola otra vez.
		if hx {
			w.Header().Set("HX-Redirect", r.URL.RequestURI())
		}
		vm := s.errorVM(r, http.StatusServiceUnavailable, textos.ProyectoVariosDemasiadasBusquedas.T(r.Context()), textos.ProyectoVariosEntraOIntenta.T(r.Context()), "") // idioma: no
		vm.Back = r.URL.RequestURI()
		s.render(w, r, vm.Code, vtrabajo.ErrorPage(vm))
	default: // con hueco y memoria, o una negativa que la propia página explica (la cuota)
		next.ServeHTTP(w, r.WithContext(ctx))
	}
}
