package api

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/codesearch"
	"jighub/internal/index"
	"jighub/internal/jigd"
	"jighub/internal/mensaje"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/tope"
)

// Moverse por el código por símbolos (internal/symbols): buscar por nombre, el esquema de un archivo y, de un nombre, sus
// definiciones candidatas con el último cambio de cada una y dónde se usa. Para un agente sustituye a leer varios archivos.

const (
	symbolsMemory      = 32 << 20 // leer y analizar unos pocos archivos de 1 MiB a la vez
	symbolsMaxResults  = 100
	symbolsMaxDefs     = 30
	symbolsRefFiles    = 40
	symbolsRefPerFile  = 10
	symbolsRefTotal    = 200
	symbolsIndexFiles  = 80
	symbolsIndexBudget = 4 * time.Second
)

func (a *API) registerSymbols() {
	b := "/api/v1/projects/{org}/{project}"
	a.handle("GET "+b+"/symbols", a.any(a.symbolSearch))
	a.handle("GET "+b+"/symbols/outline", a.any(a.symbolOutline))
	a.handle("GET "+b+"/symbols/definition", a.any(a.symbolDefinition))
	a.registerSymbolCalls() // simbolos_llamadas.go
}

type symbolJSON struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Lang  string `json:"lang"`
	Path  string `json:"path"`
	Line  int    `json:"line"`
	Col   int    `json:"col"`
	Scope string `json:"scope,omitempty"`
	Sig   string `json:"sig,omitempty"`
}

type symbolSearchJSON struct {
	Trunk   string           `json:"trunk,omitempty"` // solo si no es principal
	Tx      uint64           `json:"tx"`
	Query   string           `json:"query"`
	Symbols []symbolJSON     `json:"symbols"`
	More    bool             `json:"more"`
	Index   symbols.Coverage `json:"index"`
	// Incomplete: el índice de rutas todavía no llega a este @N; puede faltar o sobrar algo.
	Incomplete bool `json:"incomplete,omitempty"`
}

type outlineSymbolJSON struct {
	Name  string `json:"name"`
	Kind  string `json:"kind"`
	Line  int    `json:"line"`
	Col   int    `json:"col"`
	Scope string `json:"scope,omitempty"`
	Sig   string `json:"sig,omitempty"`
}

type symbolOutlineJSON struct {
	Trunk string `json:"trunk,omitempty"`
	Path  string `json:"path"`
	Tx    uint64 `json:"tx"`
	Lang  string `json:"lang"`
	// Skipped es por qué el archivo no se indexa (grande, generado, minificado, binario, ilegible); Truncated, que se indexó en
	// parte.
	Skipped   string              `json:"skipped,omitempty"`
	Truncated bool                `json:"truncated,omitempty"`
	Symbols   []outlineSymbolJSON `json:"symbols"`
	// Imports son las importaciones del archivo; `path` solo va en las que traen algo del propio proyecto (solo en principal).
	Imports []symbolImportJSON `json:"imports,omitempty"`
}

type symbolImportJSON struct {
	Name   string `json:"name"`
	Line   int    `json:"line"`
	Path   string `json:"path,omitempty"` // archivo o carpeta del proyecto; "." es la raíz
	Folder bool   `json:"folder,omitempty"`
}

type symbolChangeJSON struct {
	Tx         uint64    `json:"tx"`
	Agent      string    `json:"agent"`
	Human      string    `json:"human,omitempty"`
	Motive     string    `json:"motive"`
	At         time.Time `json:"at"`
	WholeFile  bool      `json:"whole_file"` // es el último cambio del archivo, no el de las líneas de la definición
	signedJSON           // en lo unido desde una propuesta (firma.go)
}

type symbolCandidateJSON struct {
	symbolJSON
	// Match dice que esta candidata es del tipo del valor sobre el que se llama: «sure» (el tipo está escrito) o «possible».
	Match      string            `json:"match,omitempty"`
	LastChange *symbolChangeJSON `json:"last_change"`
}

// symbolReceiverJSON es lo deducido del valor que va delante del punto.
type symbolReceiverJSON struct {
	Value   string `json:"value"`
	Type    string `json:"type"`
	Package string `json:"package,omitempty"`
}

type symbolUseJSON struct {
	Line       int    `json:"line"`
	Col        int    `json:"col"`
	Text       string `json:"text"`
	Definition bool   `json:"definition,omitempty"`
}

type symbolRefFileJSON struct {
	Path       string            `json:"path"`
	Count      int               `json:"count"`
	More       int               `json:"more,omitempty"` // usos de este archivo que no van en lines
	LastChange *symbolChangeJSON `json:"last_change"`
	Lines      []symbolUseJSON   `json:"lines"`
}

type symbolRefsJSON struct {
	Files []symbolRefFileJSON `json:"files"`
	Total int                 `json:"total"`
	More  bool                `json:"more"`
	// Partial: algún archivo no se pudo leer a tiempo; la lista no está completa.
	Partial bool `json:"partial,omitempty"`
}

type symbolDefinitionJSON struct {
	Trunk string `json:"trunk,omitempty"`
	Name  string `json:"name"`
	Tx    uint64 `json:"tx"`
	// Candidates son todas las definiciones con ese nombre: se compara el nombre, no los tipos, así que con más de una
	// cualquiera puede ser la buscada.
	Candidates []symbolCandidateJSON `json:"candidates"`
	// Receiver solo va con `line`, si se sabe el tipo del valor y alguna candidata es de él.
	Receiver   *symbolReceiverJSON `json:"receiver,omitempty"`
	More       bool                `json:"more"`
	References *symbolRefsJSON     `json:"references,omitempty"`
	Index      symbols.Coverage    `json:"index"`
	Incomplete bool                `json:"incomplete,omitempty"`
}

func (a *API) symbolService() *symbols.Service { return &symbols.Service{Q: a.d.Q, JD: a.t.JD} }

// symbolGate aparta la memoria de una consulta. Sin token hace la misma cola que la búsqueda de texto (una por dirección y con
// su fondo de memoria). Con verdadero hay que seguir con la petición que devuelve y llamar a done al acabar.
func (a *API) symbolGate(w http.ResponseWriter, r *http.Request, c caller) (*http.Request, func(), bool) {
	if !c.actor.IsAnonymous() {
		r, good := a.heavy(w, r, symbolsMemory)
		return r, func() {}, good
	}
	until := time.Now().Add(codesearch.VisitorWait)
	ctx := codesearch.EnterWithin(r.Context(), codesearch.VisitorWait)
	done := func() { codesearch.Leave(ctx) }
	busy := func() (*http.Request, func(), bool) {
		done()
		w.Header().Set("Retry-After", strconv.Itoa(max(1, int(codesearch.VisitorWait/time.Second))))
		fail(w, http.StatusServiceUnavailable, "server_busy", "Hay demasiadas búsquedas a la vez. Usa un token o vuelve a intentarlo en unos segundos.")
		return r, nil, false
	}
	if codesearch.Refused(ctx) != nil {
		return busy()
	}
	// Del fondo de las búsquedas sin cuenta, como la web: así no ocupan lo que necesita quien tiene sesión.
	bytes := min(int64(codesearch.MemoryPerSearch), tope.Heavy.Max())
	held, release, err := tope.Heavy.ReserveWithin(tope.ForSearch(ctx), bytes, max(time.Until(until), time.Second))
	if err != nil {
		return busy()
	}
	return hold(w, r.WithContext(ctx), held, bytes, release), done, true
}

// symbolBudget acota lo que se lee de jig para una respuesta: sin token, lo mismo que en la búsqueda de texto.
func symbolBudget(ctx context.Context, c caller) (context.Context, context.CancelFunc) {
	if c.actor.IsAnonymous() {
		return context.WithTimeout(ctx, codesearch.VisitorSearchTime)
	}
	return context.WithTimeout(ctx, 8*time.Second)
}

type symbolSnap struct {
	p          store.Project
	tx         uint64
	fixed      bool
	incomplete bool
}

// symbolAt comprueba el permiso, resuelve el @N de `ref` y pone al día el índice de rutas. Con falso ya contestó.
func (a *API) symbolAt(w http.ResponseWriter, r *http.Request, c caller) (symbolSnap, *http.Request, func(), bool) {
	var s symbolSnap
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return s, r, nil, false
	}
	tx, fixed, good := refParam(w, r)
	if !good {
		return s, r, nil, false
	}
	r, done, good := a.symbolGate(w, r, c)
	if !good {
		return s, r, nil, false
	}
	ctx := r.Context()
	folders, err := a.t.JD.Folders(ctx, p.JigdProject)
	if err != nil {
		done()
		a.failJD(w, err)
		return s, r, nil, false
	}
	switch {
	case tx == 0:
		tx = folders.Tip
	case tx > folders.Tip:
		done()
		fail(w, http.StatusNotFound, "not_found", "Ese @N todavía no existe.")
		return s, r, nil, false
	}
	s = symbolSnap{p: p, tx: tx, fixed: fixed}
	upToDate := func() bool {
		st, err := a.d.Q.GetIndexState(ctx, p.ID)
		return tx == 0 || err == nil && uint64(st.TouchTip) >= tx
	}
	if !upToDate() {
		cctx, cancel := context.WithTimeout(ctx, landRefreshBudget)
		defer cancel()
		if _, _, err := index.Refresh(cctx, a.d.Q, a.t.JD, p); err != nil {
			slog.WarnContext(ctx, "api: índice del tronco sin poner al día", "proyecto", p.Slug, "error", err)
		} else if _, _, err := index.RefreshPaths(cctx, a.d.Q, a.t.JD, p, 80); err != nil {
			slog.WarnContext(ctx, "api: índice de rutas sin poner al día", "proyecto", p.Slug, "error", err)
		}
		s.incomplete = !upToDate()
	}
	return s, r, done, true
}

// symbolIndex indexa al vuelo, con tope, lo que falte del @N; lo demás queda para la cola.
func (a *API) symbolIndex(ctx context.Context, s symbolSnap) symbols.Coverage {
	svc := a.symbolService()
	cover, err := svc.CoverageAt(ctx, s.p, s.tx)
	if err != nil {
		slog.WarnContext(ctx, "api: no se pudo contar el índice de símbolos", "proyecto", s.p.Slug, "error", err)
		return cover
	}
	if cover.Missing == 0 {
		return cover
	}
	cctx, cancel := context.WithTimeout(ctx, symbolsIndexBudget+3*time.Second)
	defer cancel()
	if _, _, err := svc.IndexUpTo(cctx, s.p, s.tx, symbolsIndexFiles, symbolsIndexBudget); err != nil {
		slog.WarnContext(ctx, "api: índice de símbolos sin completar", "proyecto", s.p.Slug, "error", err)
	}
	if after, err := svc.CoverageAt(ctx, s.p, s.tx); err == nil {
		cover = after
	}
	if cover.Missing > 0 && a.t.IndexSymbols != nil {
		a.t.IndexSymbols(ctx, s.p.ID, s.tx)
	}
	return cover
}

// symbolImports resuelve las importaciones de un archivo; whole es false si jig falló y la respuesta no debe recordarse.
func (a *API) symbolImports(ctx context.Context, c caller, s symbolSnap, rel string, size int64) (out []symbolImportJSON, whole bool) {
	if size > symbols.MaxBytes {
		return nil, true
	}
	bctx, cancel := symbolBudget(ctx, c)
	defer cancel()
	data, _, err := a.t.JD.ReadFile(bctx, s.p.JigdProject, s.tx, rel, symbols.MaxBytes)
	if err != nil {
		return nil, false
	}
	imports, err := a.symbolService().Imports(bctx, s.p, s.tx, rel, data)
	for _, im := range imports {
		out = append(out, symbolImportJSON{Name: im.Name, Line: im.Line, Path: im.Path, Folder: im.Dir})
	}
	return out, err == nil
}

// symbolLine es el `line` de la petición; 0 si no viene o no es un número.
func symbolLine(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("line"))
	return max(n, 0)
}

func receiverOf(r symbols.Receiver) *symbolReceiverJSON {
	return &symbolReceiverJSON{Value: r.Value, Type: r.Type, Package: r.Pkg}
}

func symbolOf(d symbols.Def) symbolJSON {
	return symbolJSON{Name: d.Name, Kind: d.Kind, Lang: d.Lang, Path: d.Path, Line: d.Line, Col: d.Col, Scope: d.Scope, Sig: d.Sig}
}

func symbolChange(c *symbols.Change) *symbolChangeJSON {
	if c == nil {
		return nil
	}
	return &symbolChangeJSON{Tx: c.Tx, Agent: c.Agent, Human: mensaje.SinCorreos(c.Human), Motive: mensaje.Titulo(c.Motive), At: c.At.UTC(), WholeFile: c.WholeFile}
}

func (a *API) symbolSearch(w http.ResponseWriter, r *http.Request, c caller) {
	q := r.URL.Query()
	text := strings.TrimSpace(q.Get("q"))
	if text == "" || utf8.RuneCountInString(text) > 100 {
		fail(w, http.StatusBadRequest, "invalid_request", "q es el nombre que buscas, de 1 a 100 caracteres.")
		return
	}
	limit := symbolsMaxResults
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			fail(w, http.StatusBadRequest, "invalid_request", "limit es un número de 1 a 100.")
			return
		}
		limit = min(n, symbolsMaxResults)
	}
	if !knownChoice(w, http.StatusUnprocessableEntity, "invalid", "match", q.Get("match"), []string{"contains", "prefix"}) {
		return
	}
	query := symbols.Query{Text: text, Contains: q.Get("match") != "prefix", Limit: limit + 1}
	if k := q.Get("kind"); k != "" {
		if !slices.Contains(symbols.Kinds, k) {
			failChoice(w, http.StatusBadRequest, "invalid_request", "kind", symbols.Kinds)
			return
		}
		query.Kinds = []string{k}
	}
	if l := q.Get("lang"); l != "" {
		if !slices.Contains(symbols.Langs, l) {
			failChoice(w, http.StatusBadRequest, "invalid_request", "lang", symbols.Langs)
			return
		}
		query.Langs = []string{l}
	}
	if t := symbolTrunkName(r); t != "" {
		a.symbolTrunkSearch(w, r, c, t, query, limit) // simbolos_troncos.go
		return
	}
	s, r, done, good := a.symbolAt(w, r, c)
	if !good {
		return
	}
	defer done()
	ctx := r.Context()
	out := symbolSearchJSON{Tx: s.tx, Query: text, Symbols: []symbolJSON{}, Incomplete: s.incomplete, Index: a.symbolIndex(ctx, s)}
	bctx, cancel := symbolBudget(ctx, c)
	defer cancel()
	defs, err := a.symbolService().Search(bctx, s.p, s.tx, query)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo buscar el símbolo.")
		return
	}
	if len(defs) > limit {
		out.More, defs = true, defs[:limit]
	}
	for _, d := range defs {
		out.Symbols = append(out.Symbols, symbolOf(d))
	}
	if s.fixed && !s.incomplete && out.Index.Missing == 0 {
		immutable(w, s.p)
	}
	ok(w, out)
}

func (a *API) symbolOutline(w http.ResponseWriter, r *http.Request, c caller) {
	rel, good := cleanPath(r.URL.Query().Get("path"))
	if !good || rel == "" {
		fail(w, http.StatusBadRequest, "invalid_request", "Falta path (la ruta de un archivo).")
		return
	}
	if t := symbolTrunkName(r); t != "" {
		a.symbolTrunkOutline(w, r, c, t, rel)
		return
	}
	s, r, done, good := a.symbolAt(w, r, c)
	if !good {
		return
	}
	defer done()
	ctx := r.Context()
	if s.incomplete { // saldría el esquema de una versión anterior
		w.Header().Set("Retry-After", "5")
		fail(w, http.StatusServiceUnavailable, "server_busy", "El índice todavía no llega a ese @N. Vuelve a intentarlo en unos segundos.")
		return
	}
	lang := symbols.LangOf(rel)
	out := symbolOutlineJSON{Path: rel, Tx: s.tx, Lang: lang, Symbols: []outlineSymbolJSON{}}
	lt, err := a.d.Q.LatestTouch(ctx, store.LatestTouchParams{ProjectID: s.p.ID, Path: rel, Tx: int64(s.tx)})
	if err == nil && lt.Op == "delete" { // con dónde quedó si se movió
		a.failLostPath(w, r, s.p, s.tx, rel, &jigd.Error{Code: "NotFound"})
		return
	}
	if err != nil {
		if a.failFolder(w, r, s.p, s.tx, rel) {
			return
		}
		fail(w, http.StatusNotFound, "not_found", "Ese archivo no existe en este @N."+findFileHint)
		return
	}
	if lang == "" {
		fail(w, http.StatusUnprocessableEntity, "unsupported", "Todavía no se entiende el lenguaje de ese archivo.")
		return
	}
	svc := a.symbolService()
	fs, err := svc.InFile(ctx, s.p, rel, uint64(lt.Tx))
	if err == nil && !fs.Indexed {
		if err = svc.IndexFile(ctx, s.p, rel, uint64(lt.Tx), lt.Size); err == nil {
			fs, err = svc.InFile(ctx, s.p, rel, uint64(lt.Tx))
		}
	}
	if err != nil {
		fail(w, http.StatusBadGateway, "server_error", "No se pudieron leer los símbolos de ese archivo.")
		return
	}
	if fs.Skip == symbols.SkipCut {
		out.Truncated = true
	} else {
		out.Skipped = fs.Skip
	}
	for _, sy := range fs.Symbols {
		out.Symbols = append(out.Symbols, outlineSymbolJSON{Name: sy.Name, Kind: sy.Kind, Line: sy.Line, Col: sy.Col, Scope: sy.Scope, Sig: sy.Sig})
	}
	imports, whole := a.symbolImports(ctx, c, s, rel, lt.Size)
	out.Imports = imports
	if s.fixed && fs.Indexed && whole {
		immutable(w, s.p)
	}
	ok(w, out)
}

func (a *API) symbolDefinition(w http.ResponseWriter, r *http.Request, c caller) {
	q := r.URL.Query()
	name := q.Get("name")
	if !symbols.ValidName(name) {
		fail(w, http.StatusBadRequest, "invalid_request", "name debe ser un identificador: letras, dígitos y guion bajo.")
		return
	}
	from, good := cleanPath(q.Get("path"))
	if !good {
		fail(w, http.StatusBadRequest, "invalid_request", msgBadPath)
		return
	}
	if t := symbolTrunkName(r); t != "" {
		a.symbolTrunkDefinition(w, r, c, t, name, from)
		return
	}
	s, r, done, good := a.symbolAt(w, r, c)
	if !good {
		return
	}
	defer done()
	ctx := r.Context()
	out := symbolDefinitionJSON{Name: name, Tx: s.tx, Candidates: []symbolCandidateJSON{}, Incomplete: s.incomplete, Index: a.symbolIndex(ctx, s)}
	svc := a.symbolService()
	// Cada paso tiene su plazo: que uno se alargue no deja sin respuesta a los siguientes.
	bctx, cancel := symbolBudget(ctx, c)
	defer cancel()
	defs, err := svc.Defs(bctx, s.p, s.tx, name, symbolsMaxDefs+1)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el índice de símbolos.")
		return
	}
	if len(defs) > symbolsMaxDefs {
		out.More, defs = true, defs[:symbolsMaxDefs]
	}
	if rv, found := svc.RankFrom(bctx, s.p, s.tx, defs, from, symbolLine(r)); found {
		out.Receiver = receiverOf(rv)
	}
	wctx, wcancel := symbolBudget(ctx, c)
	defer wcancel()
	for i, change := range svc.Why(wctx, s.p, defs) {
		out.Candidates = append(out.Candidates, symbolCandidateJSON{symbolJSON: symbolOf(defs[i]), Match: defs[i].Match, LastChange: symbolChange(change)})
	}
	if q.Get("references") != "false" {
		rctx, rcancel := symbolBudget(ctx, c)
		defer rcancel()
		refs, err := svc.References(rctx, s.p, s.tx, name, from, symbols.RefLimits{Files: symbolsRefFiles, PerFile: symbolsRefPerFile, Total: symbolsRefTotal}, nil)
		if err != nil { // las definiciones ya están: se entregan, y los usos se dicen incompletos
			slog.WarnContext(ctx, "api: no se pudieron leer los usos", "proyecto", s.p.Slug, "error", err)
			refs = symbols.Refs{Failed: true}
		}
		txs := make([]uint64, len(refs.Files))
		for i, f := range refs.Files {
			txs[i] = f.Tx
		}
		changes, err := svc.Changes(ctx, s.p, txs)
		if err != nil {
			slog.WarnContext(ctx, "api: usos sin su último cambio", "proyecto", s.p.Slug, "error", err)
		}
		rj := &symbolRefsJSON{Files: []symbolRefFileJSON{}, Total: refs.Total, More: refs.MoreFiles || refs.Capped, Partial: refs.Failed}
		for _, f := range refs.Files {
			fj := symbolRefFileJSON{Path: f.Path, Count: f.Count, More: f.More, Lines: make([]symbolUseJSON, 0, len(f.Lines))}
			if ch, found := changes[f.Tx]; found {
				ch.WholeFile = true
				fj.LastChange = symbolChange(&ch)
			}
			for _, l := range f.Lines {
				fj.Lines = append(fj.Lines, symbolUseJSON{Line: l.Line, Col: l.Col, Text: l.Text, Definition: l.IsDef})
			}
			rj.Files = append(rj.Files, fj)
		}
		out.References = rj
	}
	var last []*symbolChangeJSON
	for _, x := range out.Candidates {
		last = append(last, x.LastChange)
	}
	if out.References != nil {
		for _, x := range out.References.Files {
			last = append(last, x.LastChange)
		}
	}
	a.signSymbols(ctx, s.p.ID, last...)
	ok(w, out)
}
