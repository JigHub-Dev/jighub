package web

import (
	"context"
	"log/slog"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"jighub/internal/codesearch"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// La página de búsqueda de código y cambios de un proyecto (la paleta ⌘K está en paleta.go).
//
// La búsqueda de texto la hace jig (`search`: por significado si tiene el modelo instalado, y por palabras si no; el
// resultado dice cuál). Los archivos salen de la lista de rutas que jighub ya indexa, los cambios también del índice del
// tronco (por si jig tiene la búsqueda apagada) y los filtros se aplican aquí:
//
//	ruta:src/web    solo rutas que contienen eso (acepta * y ?: ruta:*.go)
//	agente:ana      solo lo escrito por ese agente (en código: el último cambio que tocó el archivo)
//	etiqueta:urgente solo cambios con esa etiqueta de la conversación (en código, el último cambio que tocó el archivo)
//	tarea:auth      solo cambios de tareas cuyo nombre contiene eso

// Query es una búsqueda ya separada en texto libre y filtros.
type Query struct {
	Text  string
	Paths []string
	Agent string
	Tag   string // etiqueta de la conversación (las del tronco: «urgente», «revisar»…)
	Task  string // nombre de la tarea que el agente declaró en jig
	Raw   string
	// AfterTx deja fuera de los cambios hallados en el índice los @N hasta él (0: todos). Lo pone la paleta.
	AfterTx uint64
}

// Terms son las palabras del texto libre en minúsculas.
func (q Query) Terms() []string {
	var out []string
	for _, t := range strings.Fields(strings.ToLower(q.Text)) {
		if utf8.RuneCountInString(t) >= 1 {
			out = append(out, t)
		}
	}
	return out
}

// Filtered dice si hay algún filtro puesto.
func (q Query) Filtered() bool {
	return len(q.Paths) > 0 || q.Agent != "" || q.Tag != "" || q.Task != ""
}

const (
	maxQueryBytes = 300
	maxQueryPaths = 5
)

// parseQuery separa `ruta:`, `agente:` y `etiqueta:` (con o sin comillas) del texto libre.
func parseQuery(raw string) Query {
	// Cada filtro se prueba contra cada ruta del árbol: la consulta ajena tiene tope.
	if len(raw) > maxQueryBytes {
		raw = strings.ToValidUTF8(raw[:maxQueryBytes], "")
	}
	q := Query{Raw: strings.TrimSpace(raw)}
	var free []string
	for _, tok := range splitTokens(q.Raw) {
		key, val, ok := strings.Cut(tok, ":")
		if ok && val != "" {
			switch strings.ToLower(key) {
			case "ruta", "path":
				if len(q.Paths) < maxQueryPaths {
					q.Paths = append(q.Paths, strings.Trim(val, `"`))
				}
				continue
			case "agente", "agent":
				q.Agent = strings.Trim(val, `"`)
				continue
			case "etiqueta", "tag":
				q.Tag = strings.Trim(val, `"`)
				continue
			case "tarea", "task":
				q.Task = strings.Trim(val, `"`)
				continue
			}
		}
		free = append(free, tok)
	}
	q.Text = strings.TrimSpace(strings.Join(free, " "))
	return q
}

// splitTokens parte por espacios respetando comillas: etiqueta:"mi tarea" es un solo token.
func splitTokens(s string) []string {
	var out []string
	var cur strings.Builder
	inQ := false
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, cur.String())
			cur.Reset()
		}
	}
	for _, r := range s {
		switch {
		case r == '"':
			inQ = !inQ
			cur.WriteRune(r)
		case (r == ' ' || r == '\t') && !inQ:
			flush()
		default:
			cur.WriteRune(r)
		}
	}
	flush()
	return out
}

// pathMatch dice si una ruta cumple un filtro `ruta:`. Sin comodines es «contiene» (sin distinguir mayúsculas); con * o ?
// se compara con la ruta entera o con el nombre.
func pathMatch(pattern, p string) bool {
	lp, lpat := strings.ToLower(p), strings.ToLower(pattern)
	if strings.ContainsAny(lpat, "*?[") {
		if ok, _ := path.Match(lpat, lp); ok {
			return true
		}
		ok, _ := path.Match(lpat, path.Base(lp))
		return ok
	}
	return strings.Contains(lp, lpat)
}

// isNoise dice si un archivo es de los que casi nunca se buscan a propósito: código generado, compilado o de dependencias.
// Con un filtro `ruta:` explícito se muestran igual.
func isNoise(p string) bool { return codesearch.IsNoise(p) }

func pathsMatch(patterns []string, p string) bool {
	for _, pat := range patterns {
		if !pathMatch(pat, p) {
			return false
		}
	}
	return true
}

// fuzzyScore puntúa una ruta frente a las palabras buscadas; 0 es que no coincide.
func fuzzyScore(terms []string, p string) int {
	if len(terms) == 0 {
		return 1
	}
	lp := strings.ToLower(p)
	base := path.Base(lp)
	total := 0
	for _, t := range terms {
		sc := 0
		switch {
		case base == t:
			sc = 100
		case strings.HasPrefix(base, t):
			sc = 80
		case strings.Contains(base, t):
			sc = 60
		case strings.Contains(lp, t):
			sc = 40
		case len(t) >= 3 && subsequence(t, base):
			sc = 20
		default:
			return 0
		}
		total += sc
	}
	return total*10 - min(len(lp), 9) // a igualdad, la ruta más corta primero
}

func subsequence(needle, hay string) bool {
	i := 0
	for _, r := range hay {
		if i < len(needle) && rune(needle[i]) == r {
			i++
		}
	}
	return i == len(needle)
}

// FileHit es un archivo hallado por nombre.
type FileHit struct {
	Path string
	Last *LastChange
}

// CodeHit es un trozo de código hallado por jig.
type CodeHit struct {
	Path    string
	Start   int
	End     int
	Score   float64
	Snippet []string
	Last    *LastChange
	Href    string
}

// ChangeHit es un cambio hallado.
type ChangeHit struct {
	Tx     uint64
	Agent  string
	Motive string
	Task   string
	At     time.Time
	Href   string
}

// SearchResults reúne todo lo hallado.
type SearchResults struct {
	Query    Query
	Jump     uint64 // si la consulta es un @N que existe
	Files    []FileHit
	FileMore int  // archivos que coinciden y no se muestran
	FileCut  bool // además hay otros que ni se miraron: no se sabe cuántos quedan fuera
	Code     []CodeHit
	Changes  []ChangeHit
	Agents   []string
	Tasks    []string
	Engine   string // "significado" | "palabras" | ""
	Note     string
	Pending  bool     // el índice de rutas aún no llega a la punta
	Unknown  []string // etiquetas del filtro que no existen en este proyecto
	Err      string
}

func parseJump(raw string) (uint64, bool) {
	raw = strings.TrimSpace(raw)
	n, err := strconv.ParseUint(strings.TrimPrefix(raw, "@"), 10, 64)
	if err != nil || n == 0 {
		return 0, false
	}
	return n, true
}

// failed deja dicho que una parte de la búsqueda no se pudo hacer: lo que no aparece puede existir.
func (r *SearchResults) failed(ctx context.Context, err error) {
	slog.WarnContext(ctx, "búsqueda sin terminar", "error", err)
	r.Err = "Una parte de la búsqueda falló: pueden faltar resultados. Vuelve a buscar."
}

// search resuelve una consulta. limits: archivos, código, cambios (0 omite esa lista).
func (s *Server) search(ctx context.Context, ref ProjectRef, st Status, q Query, files, code, changes int) SearchResults {
	p := ref.Project
	res := SearchResults{Query: q}
	tf := s.tagFilter(ctx, ref, q.Tag)
	res.Unknown = tf.unknown
	if tf.err != nil {
		res.failed(ctx, tf.err)
	}
	if n, ok := parseJump(q.Raw); ok && n <= st.Tip {
		res.Jump = n
	}
	terms := q.Terms()
	// Filtrar por agente, etiqueta o tarea mira el último cambio de cada archivo en el índice de rutas: si va atrasado, se dice.
	if (q.Agent != "" || q.Tag != "" || q.Task != "") && (files > 0 || code > 0) && !s.ensurePaths(ctx, p, st.Tip) {
		res.Pending = true
	}
	// archivos por nombre
	if files > 0 && (len(terms) > 0 || len(q.Paths) > 0) {
		byLast := q.Agent != "" || q.Tag != "" || q.Task != ""
		limit := files
		if byLast { // el filtro va antes del tope: lo que cumple puede estar detrás de los primeros
			limit = fileCandidates
		}
		found, ready, err := s.findFiles(ctx, p, st.Tip, terms, q.Paths, limit, true)
		if err != nil {
			res.failed(ctx, err)
		} else if !ready {
			res.Pending = true
		}
		for _, f := range found.Paths {
			res.Files = append(res.Files, FileHit{Path: f})
		}
		res.FileMore, res.FileCut = found.More, found.Cut
		if byLast {
			if res.Files, err = s.filterFilesByLast(ctx, p, st.Tip, res.Files, q, tf); err != nil {
				res.failed(ctx, err)
			}
			res.FileMore, res.FileCut = 0, found.Cut || found.More > 0 // lo que no entró entre los candidatos no se filtró
		}
		if len(res.Files) > files {
			res.FileMore += len(res.Files) - files
			res.Files = res.Files[:files]
		}
	}
	// agentes y tareas por nombre (para saltar)
	if len(terms) > 0 && !q.Filtered() {
		if ags, err := s.q.ListAgentsByUse(ctx, store.ListAgentsByUseParams{ProjectID: p.ID, Limit: 200}); err == nil {
			for _, a := range ags {
				if containsAll(a.Agent, terms) {
					res.Agents = append(res.Agents, a.Agent)
				}
			}
		}
		if ts, err := s.q.ListTasksByUse(ctx, store.ListTasksByUseParams{ProjectID: p.ID, Limit: 300}); err == nil {
			for _, t := range ts {
				if containsAll(t.Task, terms) {
					res.Tasks = append(res.Tasks, t.Task)
				}
			}
		}
	}
	// cambios: índice propio + lo que jig entienda por la consulta
	if changes > 0 && (q.Text != "" || q.Filtered()) {
		var err error
		if res.Changes, err = s.searchChanges(ctx, ref, q, tf, changes); err != nil {
			res.failed(ctx, err)
		}
	}
	// código: solo lo sabe jig
	if code > 0 && utf8.RuneCountInString(q.Text) >= 2 {
		sr, err := s.searchMemo(ctx, p, st.Tip, q.Text, 60)
		if err != nil {
			res.Err = "No pudimos buscar en el código. " + jigd.Plain(err)
		} else {
			if sr.Engine.Semantic {
				res.Engine = "significado"
			} else {
				res.Engine = "palabras"
				res.Note = "jig busca por palabras y trozos de palabra; todavía no tiene instalado el modelo que entiende sinónimos."
			}
			for _, c := range sr.Code {
				if !pathsMatch(q.Paths, c.Path) || (len(q.Paths) == 0 && isNoise(c.Path)) {
					continue
				}
				res.Code = append(res.Code, CodeHit{Path: c.Path, Start: c.Start, End: c.End, Score: c.Score, Snippet: c.Snippet})
			}
			if q.Agent != "" || q.Tag != "" || q.Task != "" {
				if res.Code, err = s.filterCodeByLast(ctx, p, st.Tip, res.Code, q, tf); err != nil {
					res.failed(ctx, err)
				}
			}
			if len(res.Code) > code {
				res.Code = res.Code[:code]
			}
			// los cambios que jig halló por significado se suman a los del índice
			res.Changes = s.mergeJigChanges(res.Changes, sr.Changes, q, tf, changes, ref)
		}
	}
	s.titleMotives(ctx, p.ID, motiveFields(res.Changes, func(h *ChangeHit) *string { return &h.Motive })...)
	for i := range res.Code {
		res.Code[i].Href = codeLinks{Base: ref.Base(), Tx: st.Tip}.PermaFile(res.Code[i].Path) + "#" + lineRange(res.Code[i].Start, res.Code[i].End)
	}
	return res
}

func lineRange(a, b int) string {
	if b <= a {
		return "L" + strconv.Itoa(a)
	}
	return "L" + strconv.Itoa(a) + "-L" + strconv.Itoa(b)
}

func containsAll(s string, terms []string) bool {
	ls := strings.ToLower(s)
	for _, t := range terms {
		if !strings.Contains(ls, t) {
			return false
		}
	}
	return true
}

func (s *Server) searchChanges(ctx context.Context, ref ProjectRef, q Query, tf tagFilterResult, limit int) ([]ChangeHit, error) {
	rows, err := s.q.SearchChanges(ctx, store.SearchChangesParams{ProjectID: ref.Project.ID, Agent: q.Agent, Task: q.Task, Q: q.Text, Restrict: tf.on, Txs: tf.list(), Lim: int32(limit), AfterTx: int64(q.AfterTx)})
	if err != nil {
		return nil, err
	}
	out := make([]ChangeHit, 0, len(rows))
	for _, r := range rows {
		out = append(out, ChangeHit{Tx: uint64(r.Tx), Agent: r.Agent, Motive: r.Motive, Task: r.Task, At: r.LandedAt.Time, Href: txHref(ref.Base(), uint64(r.Tx))})
	}
	return out, nil
}

func (s *Server) mergeJigChanges(have []ChangeHit, found []jigd.SearchChange, q Query, tf tagFilterResult, limit int, ref ProjectRef) []ChangeHit {
	seen := map[uint64]bool{}
	var out []ChangeHit
	// primero lo que jig considera más parecido
	for _, c := range found {
		if q.Agent != "" && !strings.EqualFold(c.Agent, q.Agent) {
			continue
		}
		if q.Task != "" && !strings.Contains(strings.ToLower(c.Task), strings.ToLower(q.Task)) {
			continue
		}
		if tf.on && !tf.txs[c.Tx] {
			continue
		}
		seen[c.Tx] = true
		out = append(out, ChangeHit{Tx: c.Tx, Agent: c.Agent, Motive: c.Motive, Task: c.Task, At: time.UnixMilli(c.TimeUnixMs), Href: txHref(ref.Base(), c.Tx)})
	}
	for _, h := range have {
		if !seen[h.Tx] {
			out = append(out, h)
		}
	}
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// lastOf devuelve el último cambio que tocó cada ruta (hasta tx).
func (s *Server) lastOf(ctx context.Context, p store.Project, tx uint64, paths []string) (map[string]store.TrunkIndex, error) {
	out := map[string]store.TrunkIndex{}
	if len(paths) == 0 {
		return out, nil
	}
	touches, err := s.q.LatestTouches(ctx, store.LatestTouchesParams{ProjectID: p.ID, Paths: paths, Tx: int64(tx)})
	if err != nil {
		return nil, err
	}
	seen := map[int64]bool{}
	var txs []int64
	for _, t := range touches {
		if !seen[t.Tx] {
			seen[t.Tx] = true
			txs = append(txs, t.Tx)
		}
	}
	recs, err := s.records(ctx, p, txs)
	if err != nil {
		return nil, err
	}
	for _, t := range touches {
		if rec, ok := recs[t.Tx]; ok {
			out[t.Path] = rec
		}
	}
	return out, nil
}

func lastMatches(rec store.TrunkIndex, q Query, tf tagFilterResult) bool {
	if q.Agent != "" && !strings.EqualFold(rec.Agent, q.Agent) {
		return false
	}
	if q.Task != "" && !strings.Contains(strings.ToLower(rec.Task), strings.ToLower(q.Task)) {
		return false
	}
	if tf.on && !tf.txs[uint64(rec.Tx)] {
		return false
	}
	return true
}

// tagFilterResult es el conjunto de @N que llevan la etiqueta pedida (las etiquetas son las de la conversación del tronco).
type tagFilterResult struct {
	on      bool
	txs     map[uint64]bool
	unknown []string
	err     error // no se pudieron leer las etiquetas: el filtro no deja pasar nada y hay que decirlo
}

func (t tagFilterResult) list() []int64 {
	out := make([]int64, 0, len(t.txs))
	for tx := range t.txs {
		out = append(out, int64(tx))
	}
	return out
}

// tagFilter resuelve `etiqueta:x` con el servicio de etiquetas. Una etiqueta que no existe no deja pasar nada.
func (s *Server) tagFilter(ctx context.Context, ref ProjectRef, tag string) tagFilterResult {
	if tag == "" {
		return tagFilterResult{}
	}
	out := tagFilterResult{on: true, txs: map[uint64]bool{}}
	if s.labels == nil {
		return out
	}
	keys, unknown, err := s.labels.Filter(ctx, convProject(ref), "land", []string{tag})
	out.unknown = unknown
	if err != nil {
		out.err = err
		return out
	}
	for _, k := range keys {
		if n, err := strconv.ParseUint(k, 10, 64); err == nil {
			out.txs[n] = true
		}
	}
	return out
}

func (s *Server) filterFilesByLast(ctx context.Context, p store.Project, tip uint64, in []FileHit, q Query, tf tagFilterResult) ([]FileHit, error) {
	paths := make([]string, len(in))
	for i, f := range in {
		paths[i] = f.Path
	}
	last, err := s.lastOf(ctx, p, tip, paths)
	if err != nil {
		return nil, err
	}
	var out []FileHit
	for _, f := range in {
		if rec, ok := last[f.Path]; ok && lastMatches(rec, q, tf) {
			f.Last = &LastChange{Tx: uint64(rec.Tx), Agent: rec.Agent, Motive: rec.Motive, At: rec.LandedAt.Time}
			out = append(out, f)
		}
	}
	s.titleMotives(ctx, p.ID, motiveFields(out, func(f *FileHit) *string { return &f.Last.Motive })...)
	return out, nil
}

func (s *Server) filterCodeByLast(ctx context.Context, p store.Project, tip uint64, in []CodeHit, q Query, tf tagFilterResult) ([]CodeHit, error) {
	paths := make([]string, len(in))
	for i, c := range in {
		paths[i] = c.Path
	}
	last, err := s.lastOf(ctx, p, tip, paths)
	if err != nil {
		return nil, err
	}
	var out []CodeHit
	for _, c := range in {
		if rec, ok := last[c.Path]; ok && lastMatches(rec, q, tf) {
			c.Last = &LastChange{Tx: uint64(rec.Tx), Agent: rec.Agent, Motive: rec.Motive, At: rec.LandedAt.Time}
			out = append(out, c)
		}
	}
	s.titleMotives(ctx, p.ID, motiveFields(out, func(c *CodeHit) *string { return &c.Last.Motive })...)
	return out, nil
}

// ---------- página de búsqueda ----------

// SearchVM es el dato de la página de búsqueda.
type SearchVM struct {
	Page
	Base string
	Q    string
	Res  SearchResults
	Tip  uint64
	Otro string // el tronco que se pidió; la búsqueda solo cubre principal
}

func (s *Server) searchPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if to := symbolFilterHref(ref.Base(), r.URL.Query()); to != "" {
		if r.Header.Get("HX-Request") == "true" {
			w.Header().Set("HX-Redirect", to)
			return
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	if textMode(r) { // texto exacto y expresiones regulares (code_busqueda.go)
		s.searchTextPage(w, r, ref, u)
		return
	}
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "buscar", "Buscar", Crumb{Label: "Buscar"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	raw := strings.TrimSpace(r.URL.Query().Get("q"))
	vm := SearchVM{Page: pg, Base: ref.Base(), Q: raw, Tip: pg.Status.Tip, Otro: s.otroTronco(r, ref.Project, r.URL.Query().Get("en"))}
	if raw != "" {
		_ = s.refreshInline(ctx, ref.Project, pg.Status.Tip)
		vm.Res = s.search(ctx, ref, *pg.Status, parseQuery(raw), 30, 40, 30)
		vm.MotiveRefs = s.conv.Autolinks(ctx, ref.Project.ID)
		vm.Title = raw + " · Buscar · " + ref.Project.Name
	}
	tope.Heavy.Yield(ctx, searchPageMemory) // ya buscó: quien lea despacio la página no retiene lo de una búsqueda
	s.render(w, r, http.StatusOK, searchPageView(vm))
}

// markSeg es un tramo de una línea, resaltado si coincide con alguna palabra buscada.
type markSeg struct {
	Text string
	Hit  bool
}

// markSegments parte una línea en tramos marcando las palabras buscadas (sin distinguir mayúsculas ni acentos de ASCII).
func markSegments(line string, terms []string) []markSeg {
	if len(terms) == 0 || line == "" {
		return []markSeg{{Text: line}}
	}
	low := strings.ToLower(line)
	if len(low) != len(line) { // minúsculas que cambian el largo en bytes: no se puede mapear, se deja sin marcar
		return []markSeg{{Text: line}}
	}
	hit := make([]bool, len(line))
	for _, t := range terms {
		if t == "" {
			continue
		}
		for from := 0; ; {
			i := strings.Index(low[from:], t)
			if i < 0 {
				break
			}
			for k := from + i; k < from+i+len(t); k++ {
				hit[k] = true
			}
			from += i + len(t)
		}
	}
	var out []markSeg
	start := 0
	for i := 1; i <= len(line); i++ {
		if i == len(line) || hit[i] != hit[start] {
			// no se corta en medio de un carácter UTF-8
			j := i
			for j < len(line) && !utf8.RuneStart(line[j]) {
				j++
			}
			out = append(out, markSeg{Text: line[start:j], Hit: hit[start]})
			start = j
			i = j
		}
	}
	return out
}
