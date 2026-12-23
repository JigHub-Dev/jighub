package web

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/blame"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/web/ui"
)

// Leer troncos distintos de `principal` en Código, Tronco e Historia (docs/CODIGO.md, sección «Troncos»).
//
// Todo se lee de jig a petición con `trunk` (jigd.WithTrunk en el contexto): el índice de jighub (`trunk_index`, `path_touch`,
// `blame_cache`, símbolos y búsqueda) es el de `principal` y no se mezcla con el de otro tronco. Un `@N` solo es inmutable dentro de
// su tronco, así que toda clave de memoria de estas lecturas lleva el tronco (scopeKey).
//
// Direcciones: `@N` sigue siendo de `principal`. En otro tronco el primer segmento es `tronco@N` o `tronco@tip` (la punta), con la `/`
// del nombre escrita `~` (`propuesta/12` es `propuesta~12`): `/arbol/v1@12/src`, `/archivo/v1@tip/a.go`, `/comparar/v1@10..12`.
// Donde el tronco no cabe en la ruta va en la consulta: `/historia/a.go?hasta=v1@12`, `/ir?ref=v1@12`, `/tronco?tronco=v1`.

var trunkRefRE = regexp.MustCompile(`^([a-z0-9][a-z0-9._~-]{0,63})@(tip|[0-9]+)$`)

// trunkSlug escribe el nombre de un tronco como un solo segmento de ruta.
func trunkSlug(name string) string { return ui.TrunkSlug(name) }

// trunkFromSlug deshace trunkSlug.
func trunkFromSlug(s string) string { return strings.ReplaceAll(s, "~", "/") }

// refSeg es `@N` en principal y `tronco@N` en otro tronco.
func refSeg(trunk string, tx uint64) string {
	if trunk == "" {
		return "@" + strconv.FormatUint(tx, 10)
	}
	return trunkSlug(trunk) + "@" + strconv.FormatUint(tx, 10)
}

// tipSeg es la punta de otro tronco: `tronco@tip`.
func tipSeg(trunk string) string { return trunkSlug(trunk) + "@tip" }

// rangeSeg escribe un rango del tronco: `@A..@B` en principal y `tronco@A..B` en otro.
func rangeSeg(trunk string, a, b uint64) string {
	if trunk == "" {
		return "@" + strconv.FormatUint(a, 10) + "..@" + strconv.FormatUint(b, 10)
	}
	return trunkSlug(trunk) + "@" + strconv.FormatUint(a, 10) + ".." + strconv.FormatUint(b, 10)
}

// codeRef es el primer segmento de una dirección de Código ya leído.
type codeRef struct {
	Trunk  string // "" es principal
	Tx     uint64 // 0 si sigue a la punta
	HasRef bool   // la dirección fija un @N
	Rest   string // la ruta que queda
}

// parseCodeRef separa `@N/`, `tronco@N/` o `tronco@tip/` de una ruta. ok es false si el segmento está mal escrito.
func parseCodeRef(raw string) (codeRef, bool) {
	p := strings.TrimPrefix(raw, "/")
	first, rest, _ := strings.Cut(p, "/")
	if m := trunkRefRE.FindStringSubmatch(first); m != nil {
		name := trunkFromSlug(m[1])
		if name == jigd.Principal || !trunkNameRE.MatchString(name) {
			return codeRef{}, false
		}
		if m[2] == "tip" {
			return codeRef{Trunk: name, Rest: rest}, true
		}
		n, err := strconv.ParseUint(m[2], 10, 64)
		if err != nil || n == 0 {
			return codeRef{}, false
		}
		return codeRef{Trunk: name, Tx: n, HasRef: true, Rest: rest}, true
	}
	tx, has, rest, ok := splitRef(p)
	return codeRef{Tx: tx, HasRef: has, Rest: rest}, ok
}

// parseTxRef lee un punto del tronco escrito como `@N`, `N`, `tronco@N`, `tronco@tip`, `tip` o `punta` (el formulario «Ir a @N» y
// `?hasta=`). def es el tronco que vale si el texto no trae uno.
func parseTxRef(raw, def string) (trunk string, tx uint64, tip, ok bool) {
	raw = strings.TrimSpace(raw)
	trunk = def
	switch strings.ToLower(raw) {
	case "", "punta", "tip":
		return trunk, 0, true, true
	}
	if i := strings.LastIndex(raw, "@"); i > 0 {
		name := trunkFromSlug(raw[:i])
		if name == jigd.Principal {
			name = ""
		}
		if name != "" && !trunkNameRE.MatchString(name) {
			return "", 0, false, false
		}
		trunk = name
		if raw[i+1:] == "tip" {
			return trunk, 0, true, true
		}
		raw = raw[i:]
	}
	n, err := strconv.ParseUint(strings.TrimPrefix(raw, "@"), 10, 64)
	if err != nil || n == 0 {
		return "", 0, false, false
	}
	return trunk, n, false, true
}

var rangeRe = regexp.MustCompile(`^(?:([a-z0-9][a-z0-9._~-]*)@|@)?(\d+)\.\.@?(\d+)$`)

// parseRangeT lee «@A..@B», «A..B» o «tronco@A..B». A puede ser 0 (el árbol vacío).
func parseRangeT(s string) (trunk string, a, b uint64, ok bool) {
	m := rangeRe.FindStringSubmatch(s)
	if m == nil {
		return "", 0, 0, false
	}
	trunk = trunkFromSlug(m[1])
	if trunk == jigd.Principal {
		trunk = ""
	}
	if trunk != "" && !trunkNameRE.MatchString(trunk) {
		return "", 0, 0, false
	}
	a, _ = strconv.ParseUint(m[2], 10, 64)
	b, _ = strconv.ParseUint(m[3], 10, 64)
	return trunk, a, b, true
}

// otroTronco es el tronco distinto de principal que pide una dirección de algo que solo cubre principal (búsqueda, símbolos,
// descargas, edición): `?tronco=v1`, o `v1@12` / `v1@tip` en alguno de refs (el valor de `en=` o el primer tramo de la ruta).
// "" si no pide ninguno o el tronco no existe.
func (s *Server) otroTronco(r *http.Request, p store.Project, refs ...string) string {
	names := []string{r.URL.Query().Get("tronco")}
	for _, ref := range refs {
		first, _, _ := strings.Cut(strings.TrimPrefix(ref, "/"), "/")
		if t, _, _, ok := parseTxRef(first, ""); ok {
			names = append(names, t)
		}
	}
	for _, name := range names {
		if name == "" || name == jigd.Principal || !trunkNameRE.MatchString(name) {
			continue
		}
		if _, found, err := s.trunkInfo(r.Context(), p, name); err == nil && found {
			return name
		}
	}
	return ""
}

// ---------- enlaces ----------

// TxHref es el enlace a un cambio. En principal es su página (`/cambio/N`, con conversación y revisión, que viven en el índice de
// principal); en otro tronco no hay página de cambio (ui.TrunkChangeHref).
func (r ProjectRef) TxHref(tx uint64) string {
	if r.Trunk == "" {
		return txHref(r.Base(), tx)
	}
	return ui.TrunkChangeHref(r.Base(), r.Trunk, tx)
}

// TroncoHref es la página Tronco del tronco que se mira, desde el cambio hasta (0 es la punta).
func (r ProjectRef) TroncoHref(hasta uint64) string {
	h := r.Base() + "/tronco"
	sep := "?"
	if r.Trunk != "" {
		h += sep + "tronco=" + url.QueryEscape(r.Trunk)
		sep = "&"
	}
	if hasta > 0 {
		h += sep + "hasta=" + strconv.FormatUint(hasta, 10)
	}
	return h
}

// fileBase y rawBase son las direcciones con las que un markdown resuelve sus enlaces relativos en el @tx de este tronco.
func (l codeLinks) fileBase(tx uint64) string { return l.Base + "/archivo/" + refSeg(l.Trunk, tx) }
func (l codeLinks) rawBase(tx uint64) string  { return l.Base + "/crudo/" + refSeg(l.Trunk, tx) }

// scopeKey nombra el proyecto en las claves de memoria de lo que cuelga de un @N: en otro tronco añade el tronco, porque el mismo
// @N en dos troncos son dos cambios distintos.
func scopeKey(ctx context.Context, p store.Project) string { return scopeOf(ctx, jigKey(p)) }

// jigKey es lo que distingue en una caché el proyecto de jig de una fila: el nombre solo se puede volver a usar, con otro proyecto.
func jigKey(p store.Project) string { return jigd.ProjectKey(p.ID, p.JigdProject, p.JigdCreatedMs) }

func scopeOf(ctx context.Context, project string) string {
	if t := jigd.TrunkOf(ctx); t != "" {
		return project + "|" + t
	}
	return project
}

// ---------- el tronco que se mira ----------

// trunkList trae los troncos del proyecto; lo usan la validación del nombre, la punta y el verde, y el aviso de la página.
func (s *Server) trunkList(ctx context.Context, p store.Project) (jigd.TrunksResult, error) {
	return memo(s.cache, "trunks-list:"+jigKey(p), 5*time.Second, func() (jigd.TrunksResult, error) {
		return s.jd.Trunks(jigd.WithTrunk(ctx, ""), p.JigdProject)
	})
}

func (s *Server) trunkInfo(ctx context.Context, p store.Project, name string) (jigd.TrunkInfo, bool, error) {
	res, err := s.trunkList(ctx, p)
	if err != nil {
		return jigd.TrunkInfo{}, false, err
	}
	t, ok := res.Find(name)
	return t, ok, nil
}

func (s *Server) noTrunk(w http.ResponseWriter, r *http.Request, name string) {
	s.fail(w, r, http.StatusNotFound, "Ese tronco no existe", "No hay un tronco llamado «"+name+"» en este proyecto. Mira la lista de troncos para ver cuáles hay.")
}

// inTrunk pone el tronco en el contexto (las lecturas de jig llevan `trunk`) y en la referencia del proyecto (los enlaces lo conservan).
func inTrunk(ctx context.Context, ref ProjectRef, name string) (context.Context, ProjectRef) {
	if name == "" {
		return ctx, ref
	}
	ref.Trunk = name
	return jigd.WithTrunk(ctx, name), ref
}

// scopeTrunk valida el tronco que pide la dirección y lo deja puesto en el contexto. "" es principal y no cambia nada. Si no existe
// responde 404 y devuelve false.
func (s *Server) scopeTrunk(w http.ResponseWriter, r *http.Request, ref ProjectRef, name string) (context.Context, ProjectRef, bool) {
	ctx := r.Context()
	if name == "" {
		return ctx, ref, true
	}
	_, found, err := s.trunkInfo(ctx, ref.Project, name)
	if err != nil {
		s.jigdFail(w, r, err)
		return ctx, ref, false
	}
	if !found {
		s.noTrunk(w, r, name)
		return ctx, ref, false
	}
	ctx, ref = inTrunk(ctx, ref, name)
	return ctx, ref, true
}

// codeRefOf lee el primer segmento de una dirección de Código (`@N/`, `tronco@N/`, `tronco@tip/`) y deja el tronco puesto. Una carpeta
// que se llame `algo@12` en principal no es un tronco: si `algo` no existe, el segmento vuelve a ser parte de la ruta. `@marcador/`
// redirige a la dirección con su @N. Si ya respondió (error o redirección), devuelve false.
func (s *Server) codeRefOf(w http.ResponseWriter, r *http.Request, ref ProjectRef, raw string) (context.Context, ProjectRef, codeRef, bool) {
	ctx := r.Context()
	if name, ok := markerSegment(raw); ok {
		s.redirectMarker(w, r, ref, name)
		return ctx, ref, codeRef{}, false
	}
	cr, ok := parseCodeRef(raw)
	if !ok {
		s.notFound(w, r)
		return ctx, ref, cr, false
	}
	if cr.Trunk != "" {
		_, found, err := s.trunkInfo(ctx, ref.Project, cr.Trunk)
		switch {
		case err != nil:
			s.jigdFail(w, r, err)
			return ctx, ref, cr, false
		case !found && cr.HasRef:
			cr = codeRef{Rest: strings.TrimPrefix(raw, "/")}
		case !found:
			s.noTrunk(w, r, cr.Trunk)
			return ctx, ref, cr, false
		}
	}
	ctx, ref = inTrunk(ctx, ref, cr.Trunk)
	return ctx, ref, cr, true
}

// overlayTrunk pone en st la punta y el verde del tronco del contexto: `folders` los da, pero `trunks` es la fuente documentada.
func (s *Server) overlayTrunk(ctx context.Context, p store.Project, st *Status) {
	name := jigd.TrunkOf(ctx)
	if name == "" {
		return
	}
	t, ok, err := s.trunkInfo(ctx, p, name)
	if err != nil || !ok {
		return
	}
	st.Tip = t.Tip
	st.Green, st.GreenFull = 0, 0
	if t.Green != nil {
		st.Green = *t.Green
	}
	if t.GreenFull != nil {
		st.GreenFull = *t.GreenFull
	}
	st.Incident = t.HasIncident()
}

// TroncoVM es el aviso de «estás mirando otro tronco» que llevan las páginas de Código, Tronco e Historia.
type TroncoVM struct {
	Name       string
	Purpose    string
	Origin     string // `principal@70`; vacío si no se sabe
	Closed     bool
	Tip        uint64
	Green      uint64
	SummaryRef string // dirección de su resumen, marcadores e injertos
	Principal  string // dirección de principal
}

// trunkBanner arma el aviso del tronco de la referencia; nil si se mira principal o si jig no lo conoce.
func (s *Server) trunkBanner(ctx context.Context, ref ProjectRef) *TroncoVM {
	if ref.Trunk == "" {
		return nil
	}
	t, ok, err := s.trunkInfo(ctx, ref.Project, ref.Trunk)
	if err != nil || !ok {
		return nil
	}
	b := &TroncoVM{Name: t.Name, Purpose: t.Purpose, Closed: t.IsClosed(), Tip: t.Tip, SummaryRef: trunkHref(ref.Base(), t.Name), Principal: ref.Base()}
	s.titleMotives(ctx, ref.Project.ID, &b.Purpose)
	if t.Origin != nil {
		from := t.Origin.Trunk
		if from == "" {
			from = jigd.Principal
		}
		b.Origin = from + "@" + strconv.FormatUint(t.Origin.Tx, 10)
	}
	if t.Green != nil {
		b.Green = *t.Green
	}
	return b
}

// ---------- fichas de cambios de un tronco ----------

// trunkFileLog son los cambios que tocaron un archivo hasta @tx en el tronco del contexto, del más nuevo al más viejo (hasta
// maxHistArchivo). Lo que cuelga de un @N no cambia: se guarda sin vencer.
func (s *Server) trunkFileLog(ctx context.Context, p store.Project, rel string, tx uint64) (jigd.LogPage, error) {
	key := fmt.Sprintf("tlog:%s:%d:%s", scopeKey(ctx, p), tx, rel)
	return memo(s.cache, key, forever, func() (jigd.LogPage, error) {
		return s.jd.LogQuery(ctx, p.JigdProject, jigd.LogQuery{Path: rel, To: tx, Limit: maxHistArchivo})
	})
}

// ---------- archivo: quién escribió esta versión y autoría por línea ----------

// fillAuthorTrunk es fillAuthor leyendo `log` de jig con la ruta: la versión, quién la escribió y los toques previos.
func (s *Server) fillAuthorTrunk(ctx context.Context, vm *FileVM, p store.Project) {
	pg, err := s.trunkFileLog(ctx, p, vm.Path, vm.Ref.Tx)
	if err != nil || len(pg.Records) == 0 {
		return
	}
	recs := pg.Records
	vm.Version = recs[0].Tx
	vm.Author = &LastChange{Tx: recs[0].Tx, Agent: recs[0].Agent, Motive: recs[0].Motive, At: recs[0].Time()}
	s.titleMotives(ctx, p.ID, &vm.Author.Motive)
	vm.Touches = len(recs)
	vm.Hist = make([]priorTouch, len(recs))
	for i, r := range recs {
		vm.Hist[i] = priorTouch{Tx: r.Tx}
	}
}

// blameMemo es `blame` de rel en @tx (tx > 0) del tronco del contexto, guardado en memoria: la autoría de un @N no cambia. No se
// corta con la petición: otra puede estar esperando la misma respuesta.
func (s *Server) blameMemo(ctx context.Context, p store.Project, rel string, tx uint64) (jigd.BlameResult, error) {
	return memo(s.cache, fmt.Sprintf("tblame:%s:%d:%s", scopeKey(ctx, p), tx, rel), forever, func() (jigd.BlameResult, error) {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		return s.jd.Blame(cctx, p.JigdProject, rel, tx)
	})
}

// fillBlameTrunk pide la autoría a jig en la misma petición y la guarda en memoria: `blame_cache` es de principal y no distingue
// troncos. Cada rango de jig ya trae agente, motivo y hora, así que no hace falta el índice de cambios.
func (s *Server) fillBlameTrunk(ctx context.Context, vm *FileVM, p store.Project, rel string, data []byte) {
	if vm.NLines == 1 && len(vm.Lines) == 1 && vm.Lines[0] == "" {
		vm.BState = BlameNone // archivo vacío: no hay líneas que atribuir
		return
	}
	if vm.NLines > blame.MaxLines {
		vm.BState, vm.BNote = BlameNone, "El archivo tiene más de "+strconv.Itoa(blame.MaxLines)+" líneas: no se calcula la autoría por línea."
		return
	}
	tx := vm.Ref.Tx
	br, err := s.blameMemo(ctx, p, rel, tx)
	if err != nil {
		if jigd.IsUnsupportedFile(err) || jigd.IsNotFound(err) {
			err = blame.ErrNotComputable
		}
		vm.BState, vm.BNote = blameFailure(err)
		return
	}
	const mismatch = "La autoría de jig no coincide con el archivo que se muestra."
	if br.Lines > len(vm.Lines) { // jig nunca cuenta más líneas que la vista
		vm.BState, vm.BNote = BlameFailed, mismatch
		return
	}
	lines := make([]BlameLine, br.Lines)
	for _, rg := range br.Ranges {
		btx := tx // origen desconocido: se atribuye a la versión que se mira
		if rg.Tx != nil {
			btx = *rg.Tx
		}
		for l := max(rg.From, 1); l <= rg.To && l <= br.Lines; l++ {
			lines[l-1] = BlameLine{Tx: btx, Agent: rg.Agent, Motive: rg.Motive, At: time.UnixMilli(rg.TimeUnixMs), Href: vm.Proj.TxHref(btx)}
		}
	}
	for i := range lines {
		if lines[i].Tx == 0 {
			lines[i] = BlameLine{Tx: tx, Href: vm.Proj.TxHref(tx)}
		}
	}
	lines = realignBlame(lines, data)
	if len(lines) != len(vm.Lines) {
		vm.BState, vm.BNote = BlameFailed, mismatch
		return
	}
	lineTx := make([]uint64, len(lines))
	for i := range lines {
		lineTx[i] = lines[i].Tx
	}
	if sk, ok := s.skipFormat(ctx, vm, p, rel, data, tx, lineTx, br.RenamedFrom); ok {
		for i, skipped := range sk.Skipped {
			if skipped == 0 {
				continue
			}
			older := sk.LineTx[i]
			rg := sk.Info[older]
			lines[i] = BlameLine{Tx: older, Agent: rg.Agent, Motive: rg.Motive, At: time.UnixMilli(rg.TimeUnixMs), Href: vm.Proj.TxHref(older), Skipped: skipped}
			lineTx[i] = older
		}
	}
	if mv, ok := s.followLines(ctx, vm, p, rel, data, tx, lineTx, br.RenamedFrom); ok {
		for i, from := range mv.From {
			if from.By == 0 {
				continue
			}
			older := mv.LineTx[i]
			rg := mv.Info[older]
			lines[i] = BlameLine{Tx: older, Agent: rg.Agent, Motive: rg.Motive, At: time.UnixMilli(rg.TimeUnixMs), Href: vm.Proj.TxHref(older),
				Skipped: lines[i].Skipped, MovedBy: from.By, MovedFrom: from.Path, MovedLine: from.Line}
		}
	}
	s.titleMotives(ctx, p.ID, motiveFields(lines, blameMotive)...)
	vm.setBlame(lines, blame.Result{Tx: tx, RenamedFrom: br.RenamedFrom, Truncated: br.Truncated})
}

// realignBlame reparte la autoría por línea de jig en las líneas que pinta la vista, que también parte en un "\r" suelto.
func realignBlame(lines []BlameLine, data []byte) []BlameLine {
	at := make([]uint64, len(lines))
	for i := range at {
		at[i] = uint64(i)
	}
	at = blame.Realign(at, data) // con los índices en vez de los @N: cada línea de la vista dice de cuál de jig sale
	out := make([]BlameLine, len(at))
	for i, j := range at {
		out[i] = lines[j]
	}
	return out
}

// ---------- historia y cambios incluidos ----------

// historyTrunk llena y pinta la historia de un archivo, o del tronco entero, leyendo `log` de jig con el tronco del contexto. La de
// una carpeta no se puede leer: jig solo filtra `log` por archivo (C8).
func (s *Server) historyTrunk(ctx context.Context, w http.ResponseWriter, r *http.Request, vm *CodeHistoryVM, st Status, rel string, upTo uint64) {
	p := vm.Proj.Project
	filter := vm.Filter
	var recs []jigd.Record
	var older uint64 // con filtros: jig paró de mirar aquí y queda historia por debajo
	query := func(q jigd.LogQuery, failed string) {
		pg, err := s.jd.LogQuery(ctx, p.JigdProject, filter.logQuery(q))
		if err != nil {
			vm.Note = failed + " " + jigd.Plain(err)
		}
		recs = pg.Records
		if filter.Active() && pg.More && pg.NextBefore != nil && *pg.NextBefore > 1 {
			older = *pg.NextBefore - 1
		}
	}
	switch {
	case rel == "" && filter.Active():
		query(jigd.LogQuery{To: upTo, Limit: historyPage + 1}, "No pudimos leer los cambios.")
	case rel == "":
		lr, err := s.jd.Log(ctx, p.JigdProject, 0, upTo, historyPage+1)
		if err != nil {
			vm.Note = "No pudimos leer los cambios. " + jigd.Plain(err)
		}
		recs = lr.Records
	default:
		// `cat` de jig no responde sobre una carpeta: que sea carpeta se sabe porque `tree` la lista.
		if _, err := s.folderHead(ctx, p, upTo, rel); err == nil {
			vm.IsDir = true
			vm.Note = "La historia de una carpeta solo se lee en principal: jig todavía no filtra el registro de un tronco por carpeta. Abre un archivo para ver la suya."
			vm.NoteHref = vm.Proj.Base() + "/historia/" + escPath(rel)
			break
		}
		query(jigd.LogQuery{Path: rel, To: upTo, Limit: historyPage + 1}, "No pudimos leer la historia del archivo.")
	}
	if len(recs) > historyPage {
		vm.NextTo = recs[historyPage-1].Tx - 1
	} else {
		vm.NextTo = older
	}
	for i, rec := range recs {
		if i >= historyPage {
			break
		}
		row := HistRow{Tx: rec.Tx, Agent: rec.Agent, Motive: rec.Motive, Task: rec.Task, At: rec.Time(), Files: rec.Files, State: st.stateOf(rec)}
		if rec.Kind.Of != nil {
			row.RevertOf = *rec.Kind.Of
		}
		if rec.Human != nil {
			row.Human = *rec.Human
		}
		switch {
		case filter.Active():
			row.Prev = rec.Tx - 1
		case i+1 < len(recs):
			row.Prev = recs[i+1].Tx
		}
		vm.Rows = append(vm.Rows, row)
	}
	s.titleMotives(ctx, p.ID, motiveFields(vm.Rows, histMotive)...)
	vm.Total = len(vm.Rows)
	if rel != "" {
		crumbs := s.pathCrumbs(vm.L, rel, true)
		if !vm.IsDir {
			crumbs[len(crumbs)-1].Href = vm.L.File(rel)
		}
		vm.Crumbs = append(vm.Crumbs, crumbs...)
		vm.Crumbs = append(vm.Crumbs, Crumb{Label: "historia"})
	}
	// El nombre viejo de un archivo movido dice adónde fue, como en principal.
	if rel != "" && !vm.IsDir && !filter.Active() && len(vm.Rows) > 0 {
		if _, err := s.catMemo(ctx, p, upTo, rel); jigd.IsNotFound(err) {
			cctx, cancel := context.WithTimeout(ctx, lostBudget)
			defer cancel()
			if f := s.whatBecameOf(cctx, p, vm.L.Trunk, rel, upTo); f.MovedTo != "" {
				vm.MovedTo, vm.MovedIn = f.MovedTo, f.RemovedIn
			}
		}
	}
	s.render(w, r, http.StatusOK, historyPageView(*vm))
}

// rangeChangesTrunk lista los cambios entre @A (excluido) y @B (incluido) de un tronco; con ruta, solo los que tocaron ese archivo.
func (s *Server) rangeChangesTrunk(ctx context.Context, p store.Project, st Status, a, b uint64, rel string) ([]TrunkRow, int64, error) {
	var recs []jigd.Record
	var total int64
	if rel != "" {
		pg, err := s.trunkFileLog(ctx, p, rel, b)
		if err != nil {
			return nil, 0, err
		}
		for _, rec := range pg.Records {
			if rec.Tx > a {
				recs = append(recs, rec)
			}
		}
		total = int64(len(recs))
		if len(recs) > compareChanges {
			recs = recs[:compareChanges]
		}
	} else {
		if b <= a {
			return nil, 0, nil
		}
		lr, err := s.jd.Log(ctx, p.JigdProject, a+1, b, compareChanges)
		if err != nil {
			return nil, 0, err
		}
		recs, total = lr.Records, int64(b-a) // el tronco es lineal: entre @A y @B hay B-A cambios
	}
	rows := rowsOfRecords(st, recs)
	s.titleMotives(ctx, p.ID, motiveFields(rows, trunkMotive)...)
	return rows, total, nil
}

// rowsOfRecords convierte registros de jig en filas del Tronco, con su estado respecto al verde del tronco.
func rowsOfRecords(st Status, recs []jigd.Record) []TrunkRow {
	out := make([]TrunkRow, 0, len(recs))
	for _, rec := range recs {
		row := TrunkRow{Tx: rec.Tx, Agent: rec.Agent, Motive: rec.Motive, Task: rec.Task, Files: rec.Files, At: rec.Time(),
			State: st.stateOf(rec), IsTip: rec.Tx == st.Tip, IsGreen: st.Green != 0 && rec.Tx == st.Green}
		if rec.Model != nil {
			row.Model = *rec.Model
		}
		if rec.Kind.Of != nil {
			row.RevertOf = *rec.Kind.Of
		}
		out = append(out, row)
	}
	return out
}

// ---------- la página Tronco de otro tronco ----------

// TrunkLogVM es la página Tronco de un tronco distinto de principal: sus cambios, leídos de jig.
type TrunkLogVM struct {
	Page
	Rows   []TrunkRow
	NextTo uint64
	Note   string
	// Agent, Task y Path son los filtros puestos; Path es un archivo (jig no filtra la historia por carpeta).
	Agent, Task, Path string
}

// trunkTaskScan es cuántos cambios se miran por página al filtrar por tarea, que jig no sabe filtrar.
const trunkTaskScan = 500

// Filtered dice si hay algún filtro puesto.
func (vm TrunkLogVM) Filtered() bool { return vm.Agent != "" || vm.Task != "" || vm.Path != "" }

// moreHref sigue por los cambios anteriores sin perder los filtros.
func (vm TrunkLogVM) moreHref() string {
	h := vm.Proj.TroncoHref(vm.NextTo)
	for _, f := range []struct{ k, v string }{{"agente", vm.Agent}, {"tarea", vm.Task}, {"ruta", vm.Path}} {
		if f.v != "" {
			h += "&" + f.k + "=" + url.QueryEscape(f.v)
		}
	}
	return h
}

// trunkLog es la lista de cambios de un tronco que no es principal. Agente, tarea y archivo se filtran con lo que da jig; el
// texto, las etiquetas y la revisión viven en el índice de jighub, que es el de principal, y no valen aquí.
func (s *Server) trunkLog(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, name string) {
	ctx, ref, ok := s.scopeTrunk(w, r, ref, name)
	if !ok {
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "tronco", "Tronco "+name, Crumb{Label: "Tronco", Href: ref.Base() + "/tronco"}, Crumb{Label: name})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	st := *pg.Status
	q := r.URL.Query()
	to, _ := strconv.ParseUint(q.Get("hasta"), 10, 64)
	if to == 0 || to > st.Tip {
		to = st.Tip
	}
	vm := TrunkLogVM{Page: pg, Agent: strings.TrimSpace(q.Get("agente"))}
	vm.Task, vm.Path = trunkQuery(r)
	if q.Get("q") != "" {
		vm.Note = "La búsqueda por texto, las etiquetas y la revisión leen el índice de jighub, que es el de principal: aquí no se aplican."
	}
	if vm.Path != "" {
		rel, cleanErr := cleanPath(vm.Path)
		good := cleanErr == nil
		if good {
			if _, err := s.jd.Tree(ctx, ref.Project.JigdProject, 0, rel); err == nil {
				good = false // una carpeta: jig no la filtra, y contestar vacío engañaría
			}
		}
		if !good {
			vm.Note, rel = "En un tronco de versión la ruta tiene que ser un archivo: por carpeta solo se filtra en principal. Se muestran sin filtrar por ruta.", ""
		}
		vm.Path = rel
	}
	recs, next, err := s.trunkRecords(ctx, ref.Project, vm, to)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.NextTo = next
	vm.Rows = rowsOfRecords(st, recs)
	s.titleMotives(ctx, ref.Project.ID, motiveFields(vm.Rows, trunkMotive)...)
	vm.MotiveRefs = s.conv.Autolinks(ctx, ref.Project.ID)
	s.render(w, r, http.StatusOK, trunkLogPageView(vm))
}

// trunkRecords es una página de cambios hasta @to con los filtros de vm, y desde qué @N sigue la siguiente (0: no hay más).
func (s *Server) trunkRecords(ctx context.Context, p store.Project, vm TrunkLogVM, to uint64) ([]jigd.Record, uint64, error) {
	var recs []jigd.Record
	limit, more := trunkPageSize+1, false
	if !vm.Filtered() {
		lr, err := s.jd.Log(ctx, p.JigdProject, 0, to, limit)
		if err != nil {
			return nil, 0, err
		}
		recs = lr.Records
	} else {
		if vm.Task != "" {
			limit = trunkTaskScan
		}
		res, err := s.jd.LogQuery(ctx, p.JigdProject, jigd.LogQuery{Path: vm.Path, Agent: vm.Agent, To: to, Limit: limit})
		if err != nil {
			return nil, 0, err
		}
		recs, more = res.Records, res.More
	}
	var next uint64
	if n := len(recs); n > 0 && (more || n >= limit) {
		next = recs[n-1].Tx - 1
	}
	if task := strings.ToLower(vm.Task); task != "" {
		recs = slices.DeleteFunc(recs, func(r jigd.Record) bool { return !strings.Contains(strings.ToLower(r.Task), task) })
	}
	if len(recs) > trunkPageSize {
		next = recs[trunkPageSize-1].Tx - 1
		recs = recs[:trunkPageSize]
	}
	return recs, next, nil
}

// logRows son las filas de la lista con el enlace de cada cambio apuntando a lo que cambió (`tronco@N-1..N`).
func (vm TrunkLogVM) logRows() []ui.TrunkRowProps {
	rows := trunkRows(vm.Proj.Base(), vm.Rows, TrunkExtra{Refs: vm.MotiveRefs})
	for i := range rows {
		rows[i].Href = vm.Proj.TxHref(uint64(rows[i].Tx))
	}
	return rows
}

// compareRows son las filas de «Cambios incluidos» de una comparación, con el enlace de cada cambio propio del tronco.
func compareRows(vm CompareVM) []ui.TrunkRowProps {
	rows := trunkRows(vm.Base, vm.Changes, TrunkExtra{Refs: vm.MotiveRefs})
	if vm.Proj.Trunk != "" {
		for i := range rows {
			rows[i].Href = vm.Proj.TxHref(uint64(rows[i].Tx))
		}
	}
	return rows
}

// ---------- ir a un @N ----------

// goRef lleva a lo escrito en el formulario «Ir a otro cambio» (acepta «@35», «35», «v1@35», «punta», «v1@tip» y un marcador como
// «@produccion» o «v1.4»), conservando la ruta si existe ahí. `?tronco=` dice en qué tronco se escribe un «@35» o un marcador.
func (s *Server) goRef(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	q := r.URL.Query()
	rel, _ := cleanPath(q.Get("ruta"))
	trunk, n, tip, ok := parseTxRef(q.Get("ref"), trunkParam(q.Get("tronco")))
	marker := ""
	if !ok {
		trunk = trunkParam(q.Get("tronco"))
		if marker, ok = parseMarkerRef(q.Get("ref")); !ok {
			s.fail(w, r, http.StatusBadRequest, "Eso no es un @N ni un marcador", "Escribe el número de un cambio, por ejemplo @35 (o v1@35 para otro tronco), el nombre de un marcador, o «punta».")
			return
		}
		tip = marker == "punta"
	}
	ctx, ref, ok := s.scopeTrunk(w, r, ref, trunk)
	if !ok {
		return
	}
	st, err := s.loadStatus(ctx, ref.Project)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if marker != "" && !tip {
		m, names, found, err := s.findMarker(ctx, ref.Project, marker)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		if !found {
			s.noMarker(w, r, marker, names)
			return
		}
		n = m.Tx
	} else if !tip && n > st.Tip {
		s.fail(w, r, http.StatusNotFound, "Ese @"+strconv.FormatUint(n, 10)+" todavía no existe", "El tronco va en @"+strconv.FormatUint(st.Tip, 10)+".")
		return
	}
	l := codeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: n, AtTip: tip}
	for rel != "" {
		info, err := s.jd.Cat(ctx, ref.Project.JigdProject, n, rel)
		if err == nil {
			if info.Kind == "dir" {
				http.Redirect(w, r, l.Tree(rel), http.StatusSeeOther)
			} else {
				http.Redirect(w, r, l.File(rel), http.StatusSeeOther)
			}
			return
		}
		rel = parentDir(rel) // si la ruta no existía en ese @N se sube hasta una carpeta que sí
	}
	http.Redirect(w, r, l.Tree(""), http.StatusSeeOther)
}

func parentDir(rel string) string {
	i := strings.LastIndex(rel, "/")
	if i < 0 {
		return ""
	}
	return rel[:i]
}
