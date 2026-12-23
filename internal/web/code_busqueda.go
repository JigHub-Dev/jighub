package web

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"jighub/internal/codesearch"
	"jighub/internal/escritura"
	"jighub/internal/jigd"
	"jighub/internal/jobs"
	"jighub/internal/obs"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Búsqueda de texto exacto y expresiones regulares sobre el árbol de un @N (internal/codesearch).
//
// `/buscar?modo=texto&q=...` busca en el contenido de los archivos con el motor RE2 de Go, línea por línea. Opciones: `re=1` (la
// consulta es una expresión regular), `may=1` (distinguir mayúsculas), `pal=1` (palabra completa), `en=@35` (qué @N; sin él, la
// punta), `tronco=v1` (buscar en otro tronco, también `en=v1@3`) y `pagina=N`. Filtros dentro de la consulta: `ruta:`, `-ruta:`, `lenguaje:` y `agente:`.
//
// El índice (contenido por hash de archivo, con trigramas de PostgreSQL) lo mantiene el trabajo River `index_code` para la punta;
// un @N antiguo que no está indexado se indexa al pedirlo y la página muestra el avance y se sondea sola con htmx.

// textIndexBudget es lo que una petición espera, sin cola de trabajos, a que se indexe un @N antes de mostrar el avance.
var textIndexBudget = 5 * time.Second

const (
	textPageFiles = 20 // archivos por página de resultados
	textContext   = 2  // líneas de contexto a cada lado
	textNamed     = 6  // archivos que se llaman como lo buscado
	// textPageBytes es lo que pueden pesar las líneas de una página de resultados. Con ese tope la página y sus datos caben en
	// searchPageMemory, que es lo que sigue apartado mientras la recibe quien lee despacio.
	textPageBytes = 2 << 20
	// textLineMarkup es lo que pesa una línea además de su texto y su enlace.
	textLineMarkup = 200
	// agentChunk es de cuántos archivos en cuántos se miran las fichas para agente:.
	agentChunk = 8192
	// Poner al día el índice de un árbol pesa según sus archivos; hasta indexFreeFiles va dentro de lo que apartó la búsqueda.
	indexFreeFiles = 16_384
	indexFileBytes = 512
)

// textMode dice si la petición es de la búsqueda de texto. Sin `modo` explícito: consulta vacía o con pinta de código (comillas,
// símbolos, expresión regular, filtros de lenguaje o camelCase) es texto; palabras sueltas siguen yendo a «Por significado».
func textMode(r *http.Request) bool {
	q := r.URL.Query()
	switch q.Get("modo") {
	case "texto":
		return true
	case "significado":
		return false
	}
	raw := strings.TrimSpace(q.Get("q"))
	if old := parseQuery(raw); old.Tag != "" || old.Task != "" { // etiqueta: y tarea: son filtros de «Por significado»
		return false
	}
	return raw == "" || looksLikeCode(raw)
}

// looksLikeCode dice si una consulta parece código y no una frase.
func looksLikeCode(raw string) bool {
	pat, f := codesearch.ParseQuery(raw)
	if len(f.Langs)+len(f.NotLangs)+len(f.Names)+len(f.NotNames) > 0 {
		return true
	}
	if strings.ContainsAny(pat, "\"'`(){}[];=<>\\*$^|_/") || strings.Contains(pat, "::") {
		return true
	}
	rs := []rune(pat)
	for i := 1; i+1 < len(rs); i++ {
		if rs[i] == '.' && isWordRune(rs[i-1]) && isWordRune(rs[i+1]) {
			return true
		}
		if unicode.IsLower(rs[i-1]) && unicode.IsUpper(rs[i]) { // camelCase
			return true
		}
	}
	return false
}

func isWordRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' }

// TextFileVM es un archivo con coincidencias, listo para pintar.
type TextFileVM struct {
	Path     string
	Dir      string
	Name     string
	Href     string
	Matches  int
	Capped   bool
	Trimmed  bool
	Short    bool // de este archivo la página enseña solo las primeras líneas (textPageBytes)
	Blocks   []codesearch.Block
	Last     *LastChange
	LastHref string // la ficha del cambio de Last
	Perma    string // enlace permanente al archivo en este @N; con #L12 apunta a una línea
	OnlyURL  string // la misma búsqueda solo en este archivo; se ofrece si no se ven todas sus líneas
}

// LineHref es el enlace permanente a una línea.
func (f TextFileVM) LineHref(n int) string { return f.Perma + "#L" + strconv.Itoa(n) }

// NamedHit es un archivo que se llama como lo buscado.
type NamedHit struct{ Path, Href string }

// namedFiles son los archivos de files cuya ruta lleva todas las palabras de pat, y el nombre alguna. Es un añadido: lo que
// parece código, y lo que falle aquí, no enseña nada.
func namedFiles(ctx context.Context, files []codesearch.File, pat string, l codeLinks) (out []NamedHit, total int) {
	words := strings.Fields(pat)
	if len(pat) < 2 || len(words) > 3 || strings.ContainsAny(pat, "*?(){}[]=;\"'") {
		return nil, 0
	}
	hits, total, err := codesearch.Named(ctx, files, codesearch.NameQuery{Words: words, InName: true}, textNamed)
	if err != nil {
		return nil, 0
	}
	for _, f := range hits {
		out = append(out, NamedHit{Path: f.Path, Href: l.PermaFile(f.Path)})
	}
	return out, total
}

// TextVM es el dato de la página de búsqueda de texto.
type TextVM struct {
	Page
	Trunk     string // el tronco en el que se busca si no es principal ("" es principal)
	Base      string
	Q         string
	Pattern   string
	Regex     bool
	Case      bool
	Word      bool
	En        string // lo escrito en «en» ("" es la punta)
	Tx        uint64
	Tip       uint64
	State     string // vacio | error | indexando | sin | resultados
	ErrReason string
	ErrHint   string
	Spent     error // la búsqueda se negó por tiempo gastado: la página sale con 429 y Retry-After

	Prog       codesearch.Progress
	PollURL    string
	Files      []TextFileVM
	Facets     []Facet                 // sugerencias para acotar (code_busqueda_facetas.go)
	Defs       []DefHit                // dónde se define lo buscado, si es un identificador
	all        []codesearch.FileResult // todo lo hallado, para la descarga
	Named      []NamedHit              // archivos cuya ruta lleva lo buscado (solo en la primera página)
	NamedTotal int
	NFiles     int
	NLines     int
	Cut        bool
	Slow       bool   // se cortó por plazo o por trabajo sin mirar todos los archivos
	LoginURL   string // con Slow y sin sesión: entrar y repetir la búsqueda, que dura más
	Broken     int    // archivos en los que buscar falló
	Short      bool   // algún archivo de la página sale recortado
	Unindexed  int    // archivos cuyo texto no está en el índice: no se buscó en ellos
	Behind     int    // archivos en los que agente: no se pudo comprobar: su último cambio aún no está indexado
	Pg, Pages  int
	PrevURL    string
	NextURL    string
	Considered int
	Noise      int
	Elapsed    time.Duration
	ParseHint  bool   // la consulta parece una expresión regular pero la opción está apagada
	RegexURL   string // la misma búsqueda con la opción de expresión regular
	MeaningURL string
	Examples   []TextExample
	Unknown    []string
}

// TextExample es una búsqueda de ejemplo que se puede probar con un clic.
type TextExample struct {
	Label string
	Note  string
	Href  string
}

// textParams arma la dirección de una búsqueda de texto con las mismas opciones.
func (vm TextVM) textURL(q string, page int) string {
	v := url.Values{"modo": {"texto"}}
	if q != "" {
		v.Set("q", q)
	}
	if vm.Regex {
		v.Set("re", "1")
	}
	if vm.Case {
		v.Set("may", "1")
	}
	if vm.Word {
		v.Set("pal", "1")
	}
	if vm.En != "" {
		v.Set("en", vm.En)
	}
	if page > 1 {
		v.Set("pagina", strconv.Itoa(page))
	}
	if vm.Trunk != "" {
		v.Set("tronco", vm.Trunk)
	}
	return vm.Base + "/buscar?" + v.Encode()
}

// point escribe un @N del tronco en el que se busca.
func (vm TextVM) point(n uint64) string { return escritura.Point(vm.Trunk, n) }

// principalURL es la misma búsqueda en la punta de principal.
func (vm TextVM) principalURL() string {
	c := vm
	c.Trunk, c.En = "", ""
	return c.textURL(vm.Q, 1)
}

// cache: helpers sobre la memoria de cache.go para guardar un valor ya calculado.
func (c *cache) peek(key string) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.m[key]
	if !ok || !time.Now().Before(e.exp) {
		return nil, false
	}
	return e.val, true
}

// put guarda val sin pasar por memo: también para lo que no debe heredar de otra petición su error o su resultado a medias.
func (c *cache) put(key string, val any, ttl time.Duration) {
	size := sizeOf(key, val)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.store(key, val, size, ttl)
}

// textSnapshot devuelve la lista de archivos de un @N (con hash). La guarda codesearch, con tope en bytes: aquí no se retiene, y
// sin error hay que llamar a done cuando se deja de usar.
func (s *Server) textSnapshot(ctx context.Context, p store.Project, tx uint64) (snap *codesearch.Snapshot, done func(), err error) {
	scope := scopeKey(ctx, p)
	return codesearch.Read(ctx, s.jd, p.ID, scope, p.JigdProject, tx)
}

// warmFiles: desde cuántos archivos la primera búsqueda tras arrancar pasaría de 200 ms (una llamada a jigd por carpeta).
const warmFiles = 1000

// WarmSearch lee al arrancar la lista de archivos de los proyectos grandes, para que no la pague quien busque primero.
// ctx tiene que ver todos los proyectos (mantenimiento).
func (s *Server) WarmSearch(ctx context.Context) {
	defer obs.Rescue("web.WarmSearch") // preparar de antemano nunca tumba el arranque
	projects, err := s.q.ListAllProjects(ctx)
	if err != nil {
		slog.Warn("búsqueda de texto: no se pudo preparar", "error", err)
		return
	}
	for _, p := range projects {
		if p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil { // su nombre de jig puede ser hoy otro proyecto, o ninguno
			continue
		}
		st, err := codesearch.StateOf(ctx, s.pool, p.ID)
		if err != nil || st.Files < warmFiles || !codesearch.Room(st.Files) {
			continue
		}
		_, done, err := s.textSnapshot(rls.WithOrg(ctx, p.OrgID), p, st.Tx)
		if err != nil {
			slog.Warn("búsqueda de texto: no se pudo preparar", "proyecto", p.Slug, "error", err)
			continue
		}
		done()
	}
}

// textIndex pone al día el índice de un @N hasta donde alcance el presupuesto de tiempo. Si queda trabajo, lo encola en River (si hay
// cola) y la página se sondea; sin cola, cada sondeo sigue donde quedó el anterior. tip dice que la instantánea es la punta.
func (s *Server) textIndex(ctx context.Context, p store.Project, snap *codesearch.Snapshot, tip bool) (codesearch.Progress, bool) {
	key := textIndexKey(scopeKey(ctx, p), snap.Tx) + strconv.FormatBool(tip)
	if v, ok := s.cache.peek(key); ok {
		return v.(codesearch.Progress), true
	}
	budget := textIndexBudget
	if s.jobs != nil {
		budget = 1500 * time.Millisecond
	}
	v, _, _ := s.cache.sf.Do("run-"+key, func() (any, error) {
		if extra := indexExtra(len(snap.Files), tope.Heavy); extra > 0 {
			release, ok := tope.Heavy.TryLend(extra)
			if !ok { // sin sitio ahora: la página vuelve a preguntar, y la cola lo indexa
				n := len(snap.Files)
				return codesearch.Progress{Files: n, Unique: n, Missing: n}, nil
			}
			defer release()
		}
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), budget)
		defer cancel()
		ix := &codesearch.Indexer{DB: s.pool, Jigd: s.jd, Tip: tip}
		pr, _ := ix.Ensure(cctx, p.ID, p.JigdProject, snap)
		if pr.Unique == 0 && len(snap.Files) > 0 {
			pr.Files, pr.Unique, pr.Missing = len(snap.Files), len(snap.Hashes()), max(len(snap.Hashes()), 1)
		}
		if pr.Done() {
			// Lo de un @N antiguo se limpia al rato, y lo que no cupo puede caber después: se vuelve a mirar antes.
			ttl := forever
			switch {
			case pr.Left > 0:
				ttl = time.Minute
			case !tip:
				ttl = codesearch.SweepGrace / 6
			}
			s.cache.put(key, pr, ttl)
		}
		return pr, nil
	})
	pr := v.(codesearch.Progress)
	// La cola lee de principal: otro tronco avanza con cada sondeo de la página.
	if !pr.Done() && s.jobs != nil && jigd.TrunkOf(ctx) == "" {
		_ = jobs.EnqueueIndexCode(ctx, s.jobs, jobs.IndexCodeArgs{ProjectID: p.ID, Tx: snap.Tx})
	}
	return pr, pr.Done()
}

// indexExtra es lo que hay que apartar, además de lo de la búsqueda, para poner al día el índice de un árbol de files archivos.
// Nunca tanto que no quepa con el servidor libre: quien busca ya tiene tomados lo suyo y hasta una lista entera.
func indexExtra(files int, m *tope.Memory) int64 {
	n := int64(max(files-indexFreeFiles, 0)) * indexFileBytes
	return min(n, max(m.Max()-searchMemory-searchPageMemory-codesearch.ListLimit(m), 0))
}

// textIndexKey es el principio de las claves con las que se recuerda que un @N ya está indexado. Acaba en separador para que
// olvidar @5 no olvide @50.
func textIndexKey(scope string, tx uint64) string {
	return fmt.Sprintf("tindex:%s:%d:", scope, tx)
}

func (s *Server) searchTextPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if r.URL.Query().Get("formato") == "csv" { // code_busqueda_exportar.go
		s.searchCSV(w, r, ref, u)
		return
	}
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "buscar", "Buscar", Crumb{Label: "Buscar"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm, err := s.buildTextVM(ctx, r, ref, pg)
	codesearch.Leave(ctx) // ya no busca: quien lea despacio la página no retiene el hueco
	tope.Heavy.Yield(r.Context(), searchPageMemory)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if r.Header.Get("HX-Request") == "true" && r.URL.Query().Get("parcial") == "1" {
		s.render(w, r, http.StatusOK, textBody(vm)) // 200 también sin cuota: htmx no pinta un 429 y el sondeo se quedaría girando
		return
	}
	s.render(w, r, limitStatus(w, r, vm.Spent, http.StatusOK), textSearchPage(vm))
}

func (s *Server) buildTextVM(ctx context.Context, r *http.Request, ref ProjectRef, pg Page) (TextVM, error) {
	p := ref.Project
	q := r.URL.Query()
	raw := strings.TrimSpace(q.Get("q"))
	vm := TextVM{Page: pg, Base: ref.Base(), Q: raw, Tip: pg.Status.Tip, Tx: pg.Status.Tip,
		Regex: q.Get("re") == "1", Case: q.Get("may") == "1", Word: q.Get("pal") == "1", En: strings.TrimSpace(q.Get("en"))}
	// Otro tronco se lee de jig y su texto se indexa por contenido, como el de principal. Las fichas de los cambios, los
	// símbolos y los marcadores son solo de principal.
	if name := s.otroTronco(r, p, vm.En); name != "" {
		t, found, err := s.trunkInfo(ctx, p, name)
		if err != nil {
			return vm, err
		}
		if found {
			vm.Trunk, vm.Tip, vm.Tx = name, t.Tip, t.Tip
			ctx = jigd.WithTrunk(ctx, name)
		}
	}
	vm.Title = "Buscar texto · " + p.Name
	if raw != "" {
		vm.Title = raw + " · Buscar · " + p.Name
	}
	vm.MeaningURL = vm.Base + "/buscar?modo=significado&q=" + escQuery(raw)
	if vm.Trunk != "" {
		vm.MeaningURL += "&tronco=" + escQuery(vm.Trunk)
	}
	vm.Examples = textExamples(vm)
	fail := func(reason, hint string) (TextVM, error) {
		vm.State, vm.ErrReason, vm.ErrHint = "error", reason, hint
		return vm, nil
	}
	pat, filt := codesearch.ParseQuery(raw)
	if !vm.Regex {
		pat = codesearch.Unquote(pat)
	}
	vm.Pattern = pat
	if raw == "" {
		vm.State = "vacio"
		// Desde una carpeta: la caja viene con su filtro puesto y solo falta escribir qué buscar.
		if dir, err := cleanPath(q.Get("carpeta")); err == nil && dir != "" && !strings.ContainsRune(dir, '"') {
			vm.Q = "ruta:" + quoteFilter(dir+"/**") + " "
		}
		return vm, nil
	}
	if len(raw) > 2*codesearch.MaxPattern {
		return fail("La consulta es demasiado larga.", "Acórtala a menos de "+strconv.Itoa(codesearch.MaxPattern)+" caracteres de patrón.")
	}
	// qué @N
	if vm.Trunk != "" && vm.En != "" {
		trunk, n, latest, ok := parseTxRef(vm.En, vm.Trunk)
		if !ok || trunk != vm.Trunk {
			return fail("«"+vm.En+"» no es un @N de ese tronco.", "En otro tronco se busca por número: escribe @12 o deja el campo vacío para buscar en la punta.")
		}
		vm.En = ""
		if !latest {
			vm.En = at(n)
		}
	}
	if vm.En != "" {
		n, ok := parseJump(vm.En)
		if !ok { // o un marcador: «verde» busca en lo último verificado
			bad := func() (TextVM, error) {
				return fail("«"+vm.En+"» no es un @N ni un marcador.", "Escribe un número del tronco (@35), el nombre de un marcador (verde) o deja el campo vacío para buscar en la punta.")
			}
			name, isName := parseMarkerRef(vm.En)
			if !isName {
				return bad()
			}
			if name == "punta" {
				n = vm.Tip
			} else {
				m, _, found, err := s.findMarker(ctx, p, name)
				if err != nil {
					return vm, err
				}
				if !found {
					return bad()
				}
				n = m.Tx
			}
		}
		if n > vm.Tip {
			return fail("@"+strconv.FormatUint(n, 10)+" todavía no existe.", "El tronco va en @"+strconv.FormatUint(vm.Tip, 10)+".")
		}
		vm.Tx = n
	}
	if filt.TooBig {
		return fail("Son demasiados filtros o comodines.", "Usa como mucho diez filtros, y ocho * o ? en cada ruta.")
	}
	if strings.TrimSpace(pat) == "" {
		return fail("Falta el texto que buscar.", "Los filtros solos no buscan nada: añade una palabra o una expresión, por ejemplo func ruta:*.go.")
	}
	refused := func(err error) (TextVM, error) {
		switch {
		case errors.Is(err, codesearch.ErrBusy):
			return fail("Hay demasiadas búsquedas a la vez.", "Espera unos segundos y vuelve a intentarlo.")
		case errors.Is(err, codesearch.ErrQuota):
			vm.Spent = err
			return fail("Has gastado mucho tiempo de búsqueda.", codesearch.QuotaHint(err))
		case errors.Is(err, codesearch.ErrSlowFilter):
			return fail("Los filtros costaban demasiado.", "Usa menos filtros o menos comodines.")
		}
		var unk *codesearch.UnknownLangError
		if errors.As(err, &unk) {
			vm.Unknown = unk.Langs
			return fail("No conozco el lenguaje «"+strings.Join(unk.Langs, "», «")+"».", "Usa su nombre en inglés o la extensión: lenguaje:go, lenguaje:python, lenguaje:ts.")
		}
		return vm, err
	}
	// Sin hueco o sin cuota no se compila ni se lee nada.
	m, err := codesearch.CompileFor(ctx, codesearch.Options{Pattern: pat, Regex: vm.Regex, CaseSensitive: vm.Case, Word: vm.Word})
	if err != nil {
		var se *codesearch.SyntaxError
		if errors.As(err, &se) {
			return fail(se.Reason, se.Hint)
		}
		return refused(err)
	}
	if !vm.Regex && codesearch.RegexOn() && codesearch.LooksLikeRegex(pat) {
		vm.ParseHint = true
		vm.RegexURL = vm.textURLWith(raw, true)
	}
	// árbol y filtros
	snap, done, err := s.textSnapshot(ctx, p, vm.Tx)
	switch {
	case errors.Is(err, codesearch.ErrListTooBig):
		return fail("Este proyecto tiene demasiados archivos para buscar texto en él.", "La lista de sus archivos no cabe en la memoria de este servidor. Puedes recorrer sus carpetas, o descargarlo y buscar en tu equipo.")
	case errors.Is(err, codesearch.ErrListBusy):
		return fail("El servidor está ocupado con otros proyectos grandes.", "Espera unos segundos y vuelve a intentarlo.")
	case err != nil:
		return vm, err
	}
	defer done()
	files, noise, err := codesearch.Select(ctx, filt, snap.Files)
	if err != nil {
		return refused(err)
	}
	vm.Noise = noise
	switch {
	case filt.ByAuthor() && vm.Trunk != "": // quién hizo cada cambio de otro tronco se pregunta a jig
		if files, vm.Behind, err = codesearch.ByAuthorInTrunk(ctx, s.jd, p.JigdProject, vm.Tx, filt, files); err != nil {
			return vm, err
		}
	case filt.ByAuthor():
		_ = s.refreshInline(ctx, p, vm.Tip) // las fichas de los cambios salen del índice del tronco
		kept := files[:0:0]
		for part := range slices.Chunk(files, agentChunk) {
			recs, err := s.records(ctx, p, lastTxs(part))
			if err != nil {
				return vm, err
			}
			for _, f := range part {
				switch rec, ok := recs[int64(f.LastTx)]; {
				case !ok && f.LastTx > 0:
					vm.Behind++
				case ok && filt.AuthorOK(rec.Agent):
					kept = append(kept, f)
				}
			}
		}
		files = kept
	}
	vm.Considered = len(files)
	if n, err := strconv.Atoi(q.Get("pagina")); !vm.Regex && filt.ByContent() == 0 && (err != nil || n <= 1) {
		vm.Named, vm.NamedTotal = namedFiles(ctx, files, pat, codeLinks{Base: vm.Base, Trunk: vm.Trunk, Tx: vm.Tx})
		if vm.Trunk == "" {
			vm.Defs = s.searchDefs(ctx, p, vm.Tx, pat, files, codeLinks{Base: vm.Base, Tx: vm.Tx})
		}
	}
	// índice
	prog, ready := s.textIndex(ctx, p, snap, vm.Trunk == "" && vm.Tx == vm.Tip) // otro tronco no desplaza a la punta
	vm.Prog = prog
	if !ready {
		vm.State = "indexando"
		vm.PollURL = vm.pollURL(r)
		return vm, nil
	}
	// búsqueda. Sin singleflight: el «no hay hueco», la cuota o el corte de una petición no se le pasan a las demás.
	key := fmt.Sprintf("tsearch:%s:%d:%t%t%t:%s", scopeKey(ctx, p), vm.Tx, vm.Regex, vm.Case, vm.Word, raw)
	res, cached := peek[codesearch.Result](s.cache, key)
	if !cached {
		res, err = codesearch.Search(ctx, s.pool, codesearch.Request{Project: p.ID, Files: files, Matcher: m, Context: textContext,
			Has: filt.Has, HasNot: filt.HasNot})
		if err != nil {
			return refused(err)
		}
		if res.Unindexed > 0 && prog.Left == 0 { // se borró después de indexar: la siguiente búsqueda lo rehace
			s.cache.drop(textIndexKey(scopeKey(ctx, p), vm.Tx))
		}
		if !res.Slow && res.Broken == 0 && vm.Behind == 0 && (res.Unindexed == 0 || prog.Left > 0) {
			s.cache.put(key, res, 5*time.Minute)
		}
	}
	vm.NFiles, vm.NLines, vm.Cut, vm.Elapsed = len(res.Files), res.Lines, res.Cut, res.Elapsed
	vm.all = res.Files
	vm.Facets = vm.searchFacets(res.Files)
	vm.Slow, vm.Broken, vm.Unindexed = res.Slow, res.Broken, res.Unindexed
	if _, _, anon := tope.Who(ctx); anon && res.Slow {
		vm.LoginURL = loginHref(r.URL.RequestURI())
	}
	if len(res.Files) == 0 {
		// Sin haber terminado de mirar nunca se dice «no hay coincidencias».
		if vm.State = "sin"; vm.partial() {
			vm.State = "parcial"
		}
		return vm, nil
	}
	vm.State = "resultados"
	vm.Pages = (len(res.Files) + textPageFiles - 1) / textPageFiles
	vm.Pg = 1
	if n, err := strconv.Atoi(q.Get("pagina")); err == nil && n >= 1 {
		vm.Pg = min(n, vm.Pages)
	}
	if vm.Pg > 1 {
		vm.PrevURL = vm.textURL(raw, vm.Pg-1)
	}
	if vm.Pg < vm.Pages {
		vm.NextURL = vm.textURL(raw, vm.Pg+1)
	}
	l := codeLinks{Base: vm.Base, Trunk: vm.Trunk, Tx: vm.Tx}
	lo, hi := (vm.Pg-1)*textPageFiles, min(vm.Pg*textPageFiles, len(res.Files))
	var pageRecs map[int64]store.TrunkIndex
	if vm.Trunk == "" { // el índice de cambios es el de principal: en otro tronco sus números son otros cambios
		_ = s.refreshInline(ctx, p, vm.Tip)
		pageRecs, _ = s.records(ctx, p, lastTxs(filesOf(res.Files[lo:hi])))
	}
	for _, fr := range res.Files[lo:hi] {
		dir, name := path.Split(fr.Path)
		row := TextFileVM{Path: fr.Path, Dir: dir, Name: name, Href: l.PermaFile(fr.Path), Perma: l.PermaFile(fr.Path), Matches: fr.Found.Matches, Capped: fr.Found.Capped, Trimmed: fr.Found.Trimmed, Blocks: fr.Found.Blocks}
		if rec, ok := pageRecs[int64(fr.LastTx)]; ok {
			motive, _, _ := strings.Cut(rec.Motive, "\n")
			row.Last = &LastChange{Tx: fr.LastTx, Agent: rec.Agent, Motive: motive, At: rec.LandedAt.Time}
			row.LastHref = txHref(vm.Base, fr.LastTx)
		}
		if len(res.Files) > 1 {
			row.OnlyURL = vm.onlyFileURL(fr.Path)
		}
		vm.Files = append(vm.Files, row)
	}
	vm.Short = fitPage(vm.Files, textPageBytes)
	return vm, nil
}

// fitPage recorta las líneas de una página para que no pasen de budget, repartido entre sus archivos: lo que no gasta uno pasa a
// los siguientes. No toca los datos del resultado, que puede estar guardado. Dice si recortó alguno.
func fitPage(files []TextFileVM, budget int) (short bool) {
	for i := range files {
		f := &files[i]
		share, used := budget/(len(files)-i), 0
	blocks:
		for bi, b := range f.Blocks {
			for li, l := range b {
				cost := len(lineHTML(l)) + len(f.Perma) + textLineMarkup
				if used+cost <= share {
					used += cost
					continue
				}
				// Copias: con los trozos se seguiría reteniendo lo que no se enseña.
				kept := slices.Clone(f.Blocks[:bi])
				if li > 0 {
					kept = append(kept, slices.Clone(b[:li]))
				}
				f.Blocks, f.Short, short = kept, true, true
				break blocks
			}
		}
		budget -= used
	}
	return short
}

func lastTxs(files []codesearch.File) []int64 {
	seen := map[uint64]bool{}
	var out []int64
	for _, f := range files {
		if f.LastTx > 0 && !seen[f.LastTx] {
			seen[f.LastTx] = true
			out = append(out, int64(f.LastTx))
		}
	}
	return out
}

func filesOf(rs []codesearch.FileResult) []codesearch.File {
	out := make([]codesearch.File, len(rs))
	for i, r := range rs {
		out[i] = r.File
	}
	return out
}

// textURLWith es la misma búsqueda con la expresión regular encendida o apagada.
func (vm TextVM) textURLWith(q string, regex bool) string {
	c := vm
	c.Regex = regex
	return c.textURL(q, 1)
}

// pollURL es la dirección que el sondeo de «indexando» vuelve a pedir (el mismo estado, como fragmento).
func (vm TextVM) pollURL(r *http.Request) string {
	v := r.URL.Query()
	v.Set("parcial", "1")
	return vm.Base + "/buscar?" + v.Encode()
}

// textExamples son búsquedas de ejemplo para la página vacía.
func textExamples(vm TextVM) []TextExample {
	mk := func(label, note, q string, regex, cs, word bool) TextExample {
		c := TextVM{Base: vm.Base, Trunk: vm.Trunk, Regex: regex, Case: cs, Word: word}
		return TextExample{Label: label, Note: note, Href: c.textURL(q, 1)}
	}
	return []TextExample{
		mk("func main", "texto literal", "func main", false, false, false),
		mk(`"TODO"`, "frase exacta, distinguiendo mayúsculas", `"TODO"`, false, true, true),
		mk(`func \w+Handler\(`, "expresión regular", `func \w+Handler\(`, true, true, false),
		mk("error ruta:*.go -ruta:_test", "solo archivos .go, sin pruebas", "error ruta:*.go -ruta:_test", false, false, false),
		mk("fmt.Errorf lenguaje:go", "por lenguaje", "fmt.Errorf lenguaje:go", false, true, false),
	}
}

// milesEs escribe un entero con espacio fino no separable entre miles (1 000).
func milesEs(n int) string {
	s := strconv.Itoa(n)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteString("\u00a0")
		}
		b.WriteRune(r)
	}
	return b.String()
}

// textPaletteItem es la opción «Buscar texto exacto…» de la paleta.
func textPaletteItem(base, raw string) PaletteItem {
	h := base + "/buscar?modo=texto"
	sub := "Texto literal o expresión regular en el código"
	if raw != "" {
		h += "&q=" + escQuery(raw)
		sub = "«" + raw + "» en el contenido de los archivos"
	}
	return PaletteItem{T: "Buscar texto exacto…", S: sub, H: h, I: "search"}
}

// partial dice que no se terminó de buscar: lo que se enseña puede no ser todo.
func (vm TextVM) partial() bool { return vm.Slow || vm.Broken > 0 || vm.Behind > 0 || vm.Unindexed > 0 }

// textHeadline es el titular del resumen: cuántas coincidencias (líneas) y en cuántos archivos.
func textHeadline(vm TextVM) string {
	found := milesEs(vm.NLines) + " " + pluralWord(vm.NLines, "coincidencia", "coincidencias") + " en " + plural(vm.NFiles, "archivo", "archivos")
	switch {
	case vm.Unindexed > 0 && !vm.Slow && vm.NFiles == 0:
		return "Resultado parcial: no se buscó en todos los archivos"
	case vm.partial() && vm.NFiles == 0:
		return "Resultado parcial: la búsqueda no terminó"
	case vm.partial():
		return "Resultado parcial: ≥ " + found
	case vm.State == "sin":
		return "Sin coincidencias"
	case vm.Cut:
		return "≥ " + found + " (la búsqueda se cortó)"
	}
	return found
}

// textUnindexed dice en cuántos archivos no se buscó y por qué.
func textUnindexed(vm TextVM) string {
	out := "No se buscó en "
	if vm.Cut { // cortada antes de mirar todos: pueden ser más
		out += "al menos "
	}
	out += plural(vm.Unindexed, "archivo", "archivos")
	if vm.Prog.Full {
		return out + " porque el índice de búsqueda de esta instalación está lleno y no admite proyectos nuevos. Para buscar en todo, descarga el proyecto."
	}
	if vm.Prog.Left > 0 {
		return out + " porque el índice de búsqueda guarda como mucho " + strconv.FormatInt(codesearch.MaxProjectBytes()>>20, 10) +
			" MiB de texto por proyecto. Para buscar en todo, descarga el proyecto."
	}
	return out + " porque su texto no estaba en el índice. Vuelve a buscar."
}

func textElapsed(d time.Duration) string {
	if d < time.Millisecond {
		return "menos de 1 ms"
	}
	return strconv.FormatInt(d.Milliseconds(), 10) + " ms"
}

// lineHTML arma el HTML de una línea de resultado, sin espacios de más (la línea va en `white-space: pre`): el texto escapado y las
// coincidencias en <mark>.
func lineHTML(l codesearch.Line) string {
	var b strings.Builder
	if l.CutL {
		b.WriteString(`<span class="busq-elipsis" aria-hidden="true">…</span>`)
	}
	for _, seg := range l.Segments() {
		if seg.Hit {
			b.WriteString("<mark>")
			b.WriteString(html.EscapeString(seg.Text))
			b.WriteString("</mark>")
		} else {
			b.WriteString(html.EscapeString(seg.Text))
		}
	}
	if l.CutR {
		b.WriteString(`<span class="busq-elipsis" aria-hidden="true">…</span>`)
	}
	if l.Cut {
		b.WriteString(`<span class="sr"> (línea recortada)</span>`)
	}
	return b.String()
}
