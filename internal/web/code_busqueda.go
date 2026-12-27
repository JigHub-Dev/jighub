package web

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"jighub/internal/autoria"
	"jighub/internal/codesearch"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/jobs"
	"jighub/internal/mensaje"
	"jighub/internal/obs"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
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
// símbolos, expresión regular, filtros de lenguaje o camelCase) es texto; palabras sueltas van a la página combinada, que sin
// modelo de significado las manda a texto (searchPage). `modo=cambios` pide la combinada a propósito.
func textMode(r *http.Request) bool {
	q := r.URL.Query()
	switch q.Get("modo") {
	case "texto":
		return true
	case "significado", "cambios":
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

// namedFiles son los archivos de files cuya ruta lleva todas las palabras de pat, y el nombre alguna. Es un añadido: lo que
// parece código, y lo que falle aquí, no enseña nada.
func namedFiles(ctx context.Context, snap *codesearch.Snapshot, files []codesearch.File, pat string, l vbase.CodeLinks) (out []vcodigo.NamedHit, total int) {
	words := strings.Fields(pat)
	if len(pat) < 2 || len(words) == 0 || len(words) > 3 || strings.ContainsAny(pat, "*?(){}[]=;\"'") {
		return nil, 0
	}
	longest := slices.MaxFunc(words, func(a, b string) int { return len(a) - len(b) })
	hits, total, err := codesearch.Named(ctx, snap.Narrow(files, longest), codesearch.NameQuery{Words: words, InName: true}, textNamed)
	if err != nil {
		return nil, 0
	}
	for _, f := range hits {
		out = append(out, vcodigo.NamedHit{Path: f.Path, Href: l.PermaFile(f.Path)})
	}
	return out, total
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
	key := textIndexKey(s.ambito(ctx, p), snap.Tx) + strconv.FormatBool(tip)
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

// textOmitted son los archivos de un @N que no se indexan, para la nota de la página cuando no se espera al índice.
func (s *Server) textOmitted(ctx context.Context, p store.Project, snap *codesearch.Snapshot) codesearch.Progress {
	pr, err := memo(s.cache, fmt.Sprintf("omit:%s:%d", s.ambito(ctx, p), snap.Tx), time.Minute, func() (codesearch.Progress, error) {
		out, err := codesearch.OmittedIn(context.WithoutCancel(ctx), s.pool, p.ID, snap)
		return codesearch.Progress{Files: len(snap.Files), Omitted: out}, err
	})
	if err != nil {
		slog.WarnContext(ctx, "búsqueda de texto: sin la cuenta de omitidos", "proyecto", p.Slug, "error", err)
	}
	return pr
}

// searchTree es el tamaño de árbol que se le dice al segundo motor. Si lo único que falta en la lista es poco ruido, se le deja
// mirar el árbol entero en vez de mandarle todas las rutas en cada búsqueda: lo que sobre se cruza con la lista.
func searchTree(all, listed, noise int) int {
	if noise > 0 && all-listed == noise && noise*20 <= all {
		return listed
	}
	return all
}

// textIndexKey es el principio de las claves con las que se recuerda que un @N ya está indexado. Acaba en separador para que
// olvidar @5 no olvide @50.
func textIndexKey(scope string, tx uint64) string {
	return fmt.Sprintf("tindex:%s:%d:", scope, tx)
}

func (s *Server) searchTextPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if r.URL.Query().Get("formato") == "csv" { // code_busqueda_exportar.go
		s.searchCSV(w, r, ref, u)
		return
	}
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "buscar", textos.CodigoBuscaSearch.T(ctx), vbase.Crumb{Label: textos.CodigoBuscaSearch.T(ctx)})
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
		s.render(w, r, http.StatusOK, vcodigo.TextBody(vm)) // 200 también sin cuota: htmx no pinta un 429 y el sondeo se quedaría girando
		return
	}
	s.render(w, r, limitStatus(w, r, vm.Spent, http.StatusOK), vcodigo.TextSearchPage(vm))
}

func (s *Server) buildTextVM(ctx context.Context, r *http.Request, ref vbase.ProjectRef, pg vbase.Page) (vcodigo.TextVM, error) {
	p := ref.Project
	q := r.URL.Query()
	raw := strings.TrimSpace(q.Get("q"))
	vm := vcodigo.TextVM{Page: pg, Base: ref.Base(), Q: raw, Tip: pg.Status.Tip, Tx: pg.Status.Tip,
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
	vm.Title = textos.CodigoBuscaSearchTitle.T(ctx) + " · " + p.Name
	if raw != "" {
		vm.Title = raw + " · " + textos.CodigoBuscaSearch.T(ctx) + " · " + p.Name
	}
	// El contexto de la petición, sin el tronco: el modelo es del servidor.
	if s.semanticReady(r.Context(), p) {
		vm.MeaningURL = vm.Base + "/buscar?modo=significado&q=" + vcodigo.EscQuery(raw)
		if vm.Trunk != "" {
			vm.MeaningURL += "&tronco=" + vcodigo.EscQuery(vm.Trunk)
		}
	} else {
		vm.AskedMeaning = q.Get("sin_significado") == "1"
	}
	vm.Examples = textExamples(ctx, vm)
	fail := func(reason, hint string) (vcodigo.TextVM, error) {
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
			vm.Q = textos.CodigoBuscaKeyPath.T(r.Context()) + vcodigo.QuoteFilter(dir+"/**") + " "
		}
		return vm, nil
	}
	if len(raw) > 2*codesearch.MaxPattern {
		return fail(textos.CodigoBuscaTooLong.T(ctx), textos.CodigoBuscaShorten.T(ctx, codesearch.MaxPattern))
	}
	if asked := troncosPedidos(r, vm.En); vm.Trunk == "" && len(asked) > 0 {
		if trunkNameRE.MatchString(asked[0]) {
			if _, _, err := s.trunkInfo(ctx, p, asked[0]); err != nil { // no poder preguntar no es que no exista
				return vm, err
			}
		}
		return fail(textos.CodigoBuscaNoTrunk.T(ctx, asked[0]), textos.CodigoBuscaNoTrunkHint.T(ctx))
	}
	// qué @N
	if vm.Trunk != "" && vm.En != "" {
		trunk, n, latest, ok := parseTxRef(vm.En, vm.Trunk)
		if !ok || trunk != vm.Trunk {
			return fail(textos.CodigoBuscaNotTxOfTrunk.T(ctx, vm.En), textos.CodigoBuscaOtherTrunkByNumber.T(ctx))
		}
		vm.En = ""
		if !latest {
			vm.En = vbase.At(n)
		}
	}
	if vm.En != "" {
		n, ok := parseJump(vm.En)
		if !ok { // o un marcador: «verde» busca en lo último verificado
			bad := func() (vcodigo.TextVM, error) {
				return fail(textos.CodigoBuscaNotTxNorMarker.T(ctx, vm.En), textos.CodigoBuscaTxOrMarker.T(ctx))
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
			return fail(textos.CodigoBuscaNotYet.T(ctx, n), textos.CodigoBuscaTrunkAt.T(ctx, vm.Tip))
		}
		vm.Tx = n
	}
	if filt.TooBig {
		return fail(textos.CodigoBuscaTooManyFilters.T(ctx), textos.CodigoBuscaFilterLimits.T(ctx))
	}
	if strings.TrimSpace(pat) == "" {
		return fail(textos.CodigoBuscaNoText.T(ctx), textos.CodigoBuscaOnlyFiltersHint.T(ctx))
	}
	refused := func(err error) (vcodigo.TextVM, error) {
		switch {
		case errors.Is(err, codesearch.ErrBusy):
			return fail(textos.CodigoBuscaBusyHead.T(ctx), textos.CodigoBuscaWaitRetry.T(ctx))
		case errors.Is(err, codesearch.ErrQuota):
			vm.Spent = err
			return fail(textos.CodigoBuscaSpentHead.T(ctx), codesearch.QuotaHintFor(ctx, err))
		case errors.Is(err, codesearch.ErrSlowFilter):
			return fail(textos.CodigoBuscaSlowFilterHead.T(ctx), textos.CodigoBuscaFewerFilters.T(ctx))
		}
		var unk *codesearch.UnknownLangError
		if errors.As(err, &unk) {
			vm.Unknown = unk.Langs
			sep := "», «"
			if idioma.Actual(ctx) == idioma.EN {
				sep = "”, “"
			}
			return fail(textos.CodigoBuscaUnknownLangHead.T(ctx, strings.Join(unk.Langs, sep)), textos.CodigoBuscaUnknownLangHint.T(ctx))
		}
		return vm, err
	}
	// Sin hueco o sin cuota no se compila ni se lee nada.
	m, err := codesearch.CompileFor(ctx, codesearch.Options{Pattern: pat, Regex: vm.Regex, CaseSensitive: vm.Case, Word: vm.Word})
	if err != nil {
		var se *codesearch.SyntaxError
		if errors.As(err, &se) {
			return fail(se.Explica(ctx))
		}
		return refused(err)
	}
	if !vm.Regex && codesearch.RegexOn() && codesearch.LooksLikeRegex(pat) {
		vm.ParseHint = true
		vm.RegexURL = vm.TextURLWith(raw, true)
	}
	// árbol y filtros
	snap, done, err := s.textSnapshot(ctx, p, vm.Tx)
	switch {
	case errors.Is(err, codesearch.ErrListTooBig):
		return fail(textos.CodigoBuscaTooBigHead.T(ctx), textos.CodigoBuscaTooBigHint.T(ctx))
	case errors.Is(err, codesearch.ErrListBusy):
		return fail(textos.CodigoBuscaBusyBigHead.T(ctx), textos.CodigoBuscaWaitRetry.T(ctx))
	case err != nil:
		return vm, err
	}
	defer done()
	files, noise, err := snap.Select(ctx, filt)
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
			txs := []uint64{}
			for _, f := range part {
				txs = append(txs, f.LastTx)
			}
			signed, err := autoria.Firmas(ctx, s.q, p.ID, txs) // agente: cuenta también a quien propuso
			if err != nil {
				return vm, err
			}
			for _, f := range part {
				switch rec, ok := recs[int64(f.LastTx)]; {
				case !ok && f.LastTx > 0:
					vm.Behind++
				case ok && filt.AuthorOK(rec.Agent, signed[f.LastTx].Autor):
					kept = append(kept, f)
				}
			}
		}
		files = kept
	}
	vm.Considered = len(files)
	if n, err := strconv.Atoi(q.Get("pagina")); !vm.Regex && filt.ByContent() == 0 && (err != nil || n <= 1) {
		vm.Named, vm.NamedTotal = namedFiles(ctx, snap, files, pat, vbase.CodeLinks{Base: vm.Base, Trunk: vm.Trunk, Tx: vm.Tx})
		if vm.Trunk == "" {
			vm.Defs = s.searchDefs(ctx, p, vm.Tx, pat, files, vbase.CodeLinks{Base: vm.Base, Tx: vm.Tx})
		}
	}
	// búsqueda. Sin singleflight: el «no hay hueco», la cuota o el corte de una petición no se le pasan a las demás.
	key := fmt.Sprintf("tsearch:%s:%d:%t%t%t:%s", s.ambito(ctx, p), vm.Tx, vm.Regex, vm.Case, vm.Word, raw)
	res, found := peek[codesearch.Result](s.cache, key)
	req := codesearch.Request{Project: p.ID, Files: files, Matcher: m, Context: textContext,
		Has: filt.Has, HasNot: filt.HasNot, Second: codesearch.SecondFor(s.jd, p.JigdProject, vm.Tx, vm.Trunk, filt, searchTree(len(snap.Files), len(files), noise))}
	// El motor nuevo no necesita el índice de PostgreSQL: se le pregunta antes, y si contesta no se espera por él.
	fresh := false
	if !found && codesearch.EngineTakes(req) {
		if res, found, err = codesearch.Engine(ctx, req); err != nil {
			return refused(err)
		}
		fresh, req.Second = found, nil
	}
	// índice
	var prog codesearch.Progress
	if found && res.Unindexed == 0 && codesearch.EngineAnswers() {
		prog = s.textOmitted(ctx, p, snap)
	} else {
		var ready bool
		prog, ready = s.textIndex(ctx, p, snap, vm.Trunk == "" && vm.Tx == vm.Tip) // otro tronco no desplaza a la punta
		if !ready {
			vm.Prog, vm.State = prog, "indexando"
			vm.PollURL = vm.PollURLV(r)
			return vm, nil
		}
	}
	vm.Prog = prog
	if !found {
		if res, err = codesearch.Search(ctx, s.pool, req); err != nil {
			return refused(err)
		}
		fresh = true
		if res.Unindexed > 0 && prog.Left == 0 { // se borró después de indexar: la siguiente búsqueda lo rehace
			s.cache.drop(textIndexKey(s.ambito(ctx, p), vm.Tx))
		}
	}
	if fresh && !res.Slow && res.Broken == 0 && vm.Behind == 0 && (res.Unindexed == 0 || prog.Left > 0) {
		s.cache.put(key, res, 5*time.Minute)
	}
	vm.NFiles, vm.NLines, vm.Cut, vm.Elapsed = len(res.Files), res.Lines, res.Cut, res.Elapsed
	vm.All = res.Files
	vm.Facets = vm.SearchFacets(ctx, res.Files)
	vm.Slow, vm.Broken, vm.Unindexed = res.Slow, res.Broken, res.Unindexed
	if _, _, anon := tope.Who(ctx); anon && res.Slow {
		vm.LoginURL = vbase.LoginHref(r.URL.RequestURI())
	}
	if len(res.Files) == 0 {
		// Sin haber terminado de mirar nunca se dice «no hay coincidencias».
		if vm.State = "sin"; vm.Partial() {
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
		vm.PrevURL = vm.TextURL(raw, vm.Pg-1)
	}
	if vm.Pg < vm.Pages {
		vm.NextURL = vm.TextURL(raw, vm.Pg+1)
	}
	l := vbase.CodeLinks{Base: vm.Base, Trunk: vm.Trunk, Tx: vm.Tx}
	lo, hi := (vm.Pg-1)*textPageFiles, min(vm.Pg*textPageFiles, len(res.Files))
	var pageRecs map[int64]store.TrunkIndex
	if vm.Trunk == "" { // el índice de cambios es el de principal: en otro tronco sus números son otros cambios
		_ = s.refreshInline(ctx, p, vm.Tip)
		pageRecs, _ = s.records(ctx, p, lastTxs(filesOf(res.Files[lo:hi])))
	}
	for _, fr := range res.Files[lo:hi] {
		dir, name := path.Split(fr.Path)
		row := vcodigo.TextFileVM{Path: fr.Path, Dir: dir, Name: name, Href: l.PermaFile(fr.Path), Perma: l.PermaFile(fr.Path), Matches: fr.Found.Matches, Capped: fr.Found.Capped, Trimmed: fr.Found.Trimmed, Blocks: fr.Found.Blocks}
		if rec, ok := pageRecs[int64(fr.LastTx)]; ok {
			row.Last = &vbase.LastChange{Tx: fr.LastTx, Agent: rec.Agent, Motive: mensaje.EnIdioma(ctx, textos.MotivoGuardado(ctx, mensaje.Titulo(rec.Motive))), At: rec.LandedAt.Time}
			row.LastHref = vbase.TxHref(vm.Base, fr.LastTx)
		}
		if len(res.Files) > 1 {
			row.OnlyURL = vm.OnlyFileURL(ctx, fr.Path)
		}
		vm.Files = append(vm.Files, row)
	}
	lasts := make([]*vbase.LastChange, len(vm.Files))
	for i := range vm.Files {
		lasts[i] = vm.Files[i].Last
	}
	s.signLast(ctx, p.ID, lasts...) // en otro tronco no hay ninguno
	vm.Short = fitPage(vm.Files, textPageBytes)
	return vm, nil
}

// fitPage recorta las líneas de una página para que no pasen de budget, repartido entre sus archivos: lo que no gasta uno pasa a
// los siguientes. No toca los datos del resultado, que puede estar guardado. Dice si recortó alguno.
func fitPage(files []vcodigo.TextFileVM, budget int) (short bool) {
	for i := range files {
		f := &files[i]
		share, used := budget/(len(files)-i), 0
	blocks:
		for bi, b := range f.Blocks {
			for li, l := range b {
				cost := len(vcodigo.LineHTML(l)) + len(f.Perma) + textLineMarkup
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

// textExamples son búsquedas de ejemplo para la página vacía.
func textExamples(ctx context.Context, vm vcodigo.TextVM) []vcodigo.TextExample {
	mk := func(label, note, q string, regex, cs, word bool) vcodigo.TextExample {
		c := vcodigo.TextVM{Base: vm.Base, Trunk: vm.Trunk, Regex: regex, Case: cs, Word: word}
		return vcodigo.TextExample{Label: label, Note: note, Href: c.TextURL(q, 1)}
	}
	noTests, goOnly := "error ruta:*.go -ruta:_test", "fmt.Errorf lenguaje:go" // idioma: no
	if idioma.Actual(ctx) == idioma.EN {
		noTests, goOnly = "error path:*.go -path:_test", "fmt.Errorf lang:go" // idioma: no
	}
	return []vcodigo.TextExample{
		mk("func main", textos.CodigoBuscaExLiteral.T(ctx), "func main", false, false, false),
		mk(`"TODO"`, textos.CodigoBuscaExPhrase.T(ctx), `"TODO"`, false, true, true),
		mk(`func \w+Handler\(`, textos.CodigoBuscaExRegex.T(ctx), `func \w+Handler\(`, true, true, false),
		mk(noTests, textos.CodigoBuscaExNoTests.T(ctx), noTests, false, false, false),
		mk(goOnly, textos.CodigoBuscaExLang.T(ctx), goOnly, false, true, false),
	}
}

// textPaletteItem es la opción «Buscar texto exacto…» de la paleta.
func textPaletteItem(ctx context.Context, base, raw string) PaletteItem {
	h := base + "/buscar?modo=texto"
	sub := textos.BarraPaletaTextoLiteral.T(ctx)
	if raw != "" {
		h += "&q=" + vcodigo.EscQuery(raw)
		sub = textos.BarraPaletaEnElContenido.T(ctx, raw)
	}
	return PaletteItem{T: textos.BarraPaletaTextoExacto.T(ctx), S: sub, H: h, I: "search"}
}
