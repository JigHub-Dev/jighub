package web

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/blame"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/trunks"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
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

// trunkFromSlug deshace trunkSlug.
func trunkFromSlug(s string) string { return strings.ReplaceAll(s, "~", "/") }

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
	for _, name := range troncosPedidos(r, refs...) {
		if !trunkNameRE.MatchString(name) {
			continue
		}
		if _, found, err := s.trunkInfo(r.Context(), p, name); err == nil && found {
			return name
		}
	}
	return ""
}

// troncosPedidos son los troncos distintos de principal que nombra una dirección, existan o no.
func troncosPedidos(r *http.Request, refs ...string) []string {
	names := []string{r.URL.Query().Get("tronco")}
	for _, ref := range refs {
		first, _, _ := strings.Cut(strings.TrimPrefix(ref, "/"), "/")
		if t, _, _, ok := parseTxRef(first, ""); ok {
			names = append(names, t)
		}
	}
	return slices.DeleteFunc(names, func(name string) bool { return name == "" || name == jigd.Principal })
}

// ---------- enlaces ----------

// scopeKey nombra el proyecto en las claves de memoria de lo que cuelga de un @N: en otro tronco añade el tronco, porque el mismo
// @N en dos troncos son dos cambios distintos.
func scopeKey(ctx context.Context, p store.Project) string { return scopeOf(ctx, jigKey(p)) }

// ambito y llave son scopeKey y jigKey para una caché de lo leído de jig: quien no es miembro lee las claves tapadas y no
// comparte entradas con quien las ve.
func (s *Server) ambito(ctx context.Context, p store.Project) string {
	return scopeOf(ctx, s.llave(ctx, p))
}

func (s *Server) llave(ctx context.Context, p store.Project) string {
	k := jigKey(p)
	if s.jd.ReceiveOnly(ctx, p.JigdProject) { // `jig push` sustituye el @1 de un proyecto recién creado: otra historia, otra llave
		k += "+push"
	}
	if p.Visibility == authz.VisPrivate || s.jd == nil {
		return k
	}
	return k + s.jd.Vista(ctx, p.JigdProject) // al final: borrar por el prefijo jigKey(p) se lleva todas las vistas
}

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
	return memo(s.cache, "trunks-list:"+s.llave(ctx, p), 5*time.Second, func() (jigd.TrunksResult, error) {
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
	s.fail(w, r, http.StatusNotFound, textos.RevisionAgentesTroncoNoExiste.T(r.Context()), textos.RevisionAgentesTroncoNoHay.T(r.Context(), name))
}

// inTrunk pone el tronco en el contexto (las lecturas de jig llevan `trunk`) y en la referencia del proyecto (los enlaces lo conservan).
func inTrunk(ctx context.Context, ref vbase.ProjectRef, name string) (context.Context, vbase.ProjectRef) {
	if name == "" {
		return ctx, ref
	}
	ref.Trunk = name
	return jigd.WithTrunk(ctx, name), ref
}

// scopeTrunk valida el tronco que pide la dirección y lo deja puesto en el contexto. "" es principal y no cambia nada. Si no existe
// responde 404 y devuelve false.
func (s *Server) scopeTrunk(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, name string) (context.Context, vbase.ProjectRef, bool) {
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
func (s *Server) codeRefOf(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, raw string) (context.Context, vbase.ProjectRef, codeRef, bool) {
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
func (s *Server) overlayTrunk(ctx context.Context, p store.Project, st *vbase.Status) {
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
	st.Incident, st.IncidentID, st.IncidentTrunk = t.HasIncident(), 0, ""
	if t.Incident != nil {
		st.IncidentID, st.IncidentTrunk = int64(*t.Incident), name
	}
}

// trunkBanner arma el aviso del tronco de la referencia; nil si se mira principal o si jig no lo conoce.
func (s *Server) trunkBanner(ctx context.Context, ref vbase.ProjectRef) *vbase.TroncoVM {
	if ref.Trunk == "" {
		return nil
	}
	t, ok, err := s.trunkInfo(ctx, ref.Project, ref.Trunk)
	if err != nil || !ok {
		return nil
	}
	b := &vbase.TroncoVM{Name: t.Name, Purpose: t.Purpose, Closed: t.IsClosed(), Tip: t.Tip, SummaryRef: vcodigo.TrunkHref(ref.Base(), t.Name), Principal: ref.Base()}
	s.titleMotives(ctx, ref.Project.ID, &b.Purpose)
	b.Purpose = trunks.ProposalPurposeIn(ctx, b.Name, b.Purpose)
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
	key := fmt.Sprintf("tlog:%s:%d:%s", s.ambito(ctx, p), tx, rel)
	return memo(s.cache, key, forever, func() (jigd.LogPage, error) {
		return s.jd.LogQuery(ctx, p.JigdProject, jigd.LogQuery{Path: rel, To: tx, Limit: vbase.MaxHistArchivo})
	})
}

// ---------- archivo: quién escribió esta versión y autoría por línea ----------

// fillAuthorTrunk es fillAuthor leyendo `log` de jig con la ruta: la versión, quién la escribió y los toques previos.
func (s *Server) fillAuthorTrunk(ctx context.Context, vm *vbase.FileVM, p store.Project) {
	pg, err := s.trunkFileLog(ctx, p, vm.Path, vm.Ref.Tx)
	if err != nil || len(pg.Records) == 0 {
		return
	}
	recs := pg.Records
	vm.Version = recs[0].Tx
	vm.Author = &vbase.LastChange{Tx: recs[0].Tx, Agent: recs[0].Agent, Motive: recs[0].ListedMotive(), At: recs[0].Time()}
	s.titleMotives(ctx, p.ID, &vm.Author.Motive)
	vm.Touches = len(recs)
	vm.Hist = make([]vbase.PriorTouch, len(recs))
	for i, r := range recs {
		vm.Hist[i] = vbase.PriorTouch{Tx: r.Tx}
	}
}

// blameMemo es `blame` de rel en @tx (tx > 0) del tronco del contexto, guardado en memoria: la autoría de un @N no cambia. No se
// corta con la petición: otra puede estar esperando la misma respuesta.
func (s *Server) blameMemo(ctx context.Context, p store.Project, rel string, tx uint64) (jigd.BlameResult, error) {
	return memo(s.cache, fmt.Sprintf("tblame:%s:%d:%s", s.ambito(ctx, p), tx, rel), forever, func() (jigd.BlameResult, error) {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		return s.jd.Blame(cctx, p.JigdProject, rel, tx)
	})
}

// fillBlameTrunk pide la autoría a jig en la misma petición y la guarda en memoria: `blame_cache` es de principal y no distingue
// troncos. Cada rango de jig ya trae agente, motivo y hora, así que no hace falta el índice de cambios.
func (s *Server) fillBlameTrunk(ctx context.Context, vm *vbase.FileVM, p store.Project, rel string, data []byte) {
	if vm.NLines == 1 && len(vm.Lines) == 1 && vm.Lines[0] == "" {
		vm.BState = vbase.BlameNone // archivo vacío: no hay líneas que atribuir
		return
	}
	if vm.NLines > blame.MaxLines {
		vm.BState, vm.BNote = vbase.BlameNone, textos.RevisionAgentesTroncoSinAutoria.T(ctx, blame.MaxLines)
		return
	}
	tx := cmp.Or(vm.Version, vm.Ref.Tx) // el último que cambió el archivo, como en principal y en la API (jigd.BlameVersion)
	br, err := s.blameMemo(ctx, p, rel, tx)
	if err != nil {
		if jigd.IsUnsupportedFile(err) || jigd.IsNotFound(err) {
			err = blame.ErrNotComputable
		}
		vm.BState, vm.BNote = blameFailureIn(ctx, err)
		return
	}
	mismatch := textos.RevisionAgentesTroncoAutoriaNoCoincide.T(ctx)
	if br.Lines > len(vm.Lines) { // jig nunca cuenta más líneas que la vista
		vm.BState, vm.BNote = vbase.BlameFailed, mismatch
		return
	}
	lines := make([]vbase.BlameLine, br.Lines)
	for _, rg := range br.Ranges {
		btx := tx // origen desconocido: se atribuye a la versión que se mira
		if rg.Tx != nil {
			btx = *rg.Tx
		}
		for l := max(rg.From, 1); l <= rg.To && l <= br.Lines; l++ {
			lines[l-1] = vbase.BlameLine{Tx: btx, Agent: rg.Agent, Motive: rg.Motive, At: time.UnixMilli(rg.TimeUnixMs), Href: vm.Proj.TxHref(btx)}
		}
	}
	for i := range lines {
		if lines[i].Tx == 0 {
			lines[i] = vbase.BlameLine{Tx: tx, Href: vm.Proj.TxHref(tx)}
		}
	}
	lines = realignBlame(lines, data)
	if len(lines) != len(vm.Lines) {
		vm.BState, vm.BNote = vbase.BlameFailed, mismatch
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
			lines[i] = vbase.BlameLine{Tx: older, Agent: rg.Agent, Motive: rg.Motive, At: time.UnixMilli(rg.TimeUnixMs), Href: vm.Proj.TxHref(older), Skipped: skipped}
			lineTx[i] = older
		}
	}
	times := make([]int64, len(br.Ranges))
	for i, rg := range br.Ranges {
		times[i] = rg.TimeUnixMs
	}
	if mv, ok := s.followLines(ctx, vm, p, rel, data, tx, lineTx, br.RenamedFrom, times, nil); ok {
		for i, from := range mv.From {
			if from.By == 0 {
				continue
			}
			older := mv.LineTx[i]
			rg := mv.Info[older]
			lines[i] = vbase.BlameLine{Tx: older, Agent: rg.Agent, Motive: rg.Motive, At: time.UnixMilli(rg.TimeUnixMs), Href: vm.Proj.TxHref(older),
				Skipped: lines[i].Skipped}
			markOrigin(&lines[i], from)
		}
	}
	s.titleMotives(ctx, p.ID, motiveFields(lines, blameMotive)...)
	vm.SetBlame(lines, blame.Result{Tx: tx, RenamedFrom: br.RenamedFrom, Truncated: br.Truncated})
}

// realignBlame reparte la autoría por línea de jig en las líneas que pinta la vista, que también parte en un "\r" suelto.
func realignBlame(lines []vbase.BlameLine, data []byte) []vbase.BlameLine {
	at := make([]uint64, len(lines))
	for i := range at {
		at[i] = uint64(i)
	}
	at = blame.Realign(at, data) // con los índices en vez de los @N: cada línea de la vista dice de cuál de jig sale
	out := make([]vbase.BlameLine, len(at))
	for i, j := range at {
		out[i] = lines[j]
	}
	return out
}

// ---------- historia y cambios incluidos ----------

// historyTrunk llena y pinta la historia de un archivo, o del tronco entero, leyendo `log` de jig con el tronco del contexto. La de
// una carpeta no se puede leer: jig solo filtra `log` por archivo (C8).
func (s *Server) historyTrunk(ctx context.Context, w http.ResponseWriter, r *http.Request, vm *vcodigo.CodeHistoryVM, st vbase.Status, rel string, upTo uint64) {
	p := vm.Proj.Project
	filter := vm.Filter
	var recs []jigd.Record
	var older uint64 // con filtros: jig paró de mirar aquí y queda historia por debajo
	query := func(q jigd.LogQuery, failed string) {
		pg, err := s.jd.LogQuery(ctx, p.JigdProject, filter.LogQuery(q))
		if err != nil {
			vm.Note = failed + " " + jigd.PlainIn(r.Context(), err)
		}
		recs = pg.Records
		if filter.Active() && pg.More && pg.NextBefore != nil && *pg.NextBefore > 1 {
			older = *pg.NextBefore - 1
		}
	}
	switch {
	case rel == "" && filter.Active():
		query(jigd.LogQuery{To: upTo, Limit: historyPage + 1}, textos.RevisionAgentesTroncoNoLeimosCambios.T(ctx))
	case rel == "":
		lr, err := s.jd.Log(ctx, p.JigdProject, 0, upTo, historyPage+1)
		if err != nil {
			vm.Note = textos.RevisionAgentesTroncoNoLeimosCambios.T(ctx) + " " + jigd.PlainIn(r.Context(), err)
		}
		recs = lr.Records
	default:
		// `cat` de jig no responde sobre una carpeta: que sea carpeta se sabe porque `tree` la lista.
		if _, err := s.folderHead(ctx, p, upTo, rel); err == nil {
			vm.IsDir = true
			vm.Note = textos.RevisionAgentesTroncoHistoriaCarpeta.T(ctx)
			vm.NoteHref = vm.Proj.Base() + "/historia/" + vbase.EscPath(rel)
			break
		}
		query(jigd.LogQuery{Path: rel, To: upTo, Limit: historyPage + 1}, textos.RevisionAgentesTroncoNoLeimosHistoria.T(ctx))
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
		row := vcodigo.HistRow{Tx: rec.Tx, Agent: rec.Agent, Motive: rec.ListedMotive(), Task: rec.Task, At: rec.Time(), Files: rec.Files, State: st.StateOfCtx(ctx, rec)}
		row.GitAuthor, _ = rec.GitAuthor()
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
	vm.De = titleListed(ctx, s, p.ID, vm.Rows, histTx, histMotive)
	vm.Total = len(vm.Rows)
	if rel != "" {
		crumbs := s.pathCrumbs(vm.L, rel, true)
		if !vm.IsDir {
			crumbs[len(crumbs)-1].Href = vm.L.File(rel)
		}
		vm.Crumbs = append(vm.Crumbs, crumbs...)
		vm.Crumbs = append(vm.Crumbs, vbase.Crumb{Label: textos.RevisionAgentesTroncoMigaHistoria.T(ctx)})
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
	s.render(w, r, http.StatusOK, vcodigo.HistoryPageView(*vm))
}

// rangeChangesTrunk lista los cambios entre @A (excluido) y @B (incluido) de un tronco; con ruta, solo los que tocaron ese archivo.
func (s *Server) rangeChangesTrunk(ctx context.Context, p store.Project, st vbase.Status, a, b uint64, rel string) ([]vbase.TrunkRow, int64, error) {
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
	rows := rowsOfRecordsCtx(ctx, st, recs)
	s.titleTrunk(ctx, p.ID, rows)
	s.signTrunk(ctx, p.ID, rows)
	return rows, total, nil
}

// rowsOfRecords convierte registros de jig en filas del Tronco, con su estado respecto al verde del tronco.
func rowsOfRecords(st vbase.Status, recs []jigd.Record) []vbase.TrunkRow {
	return rowsOfRecordsCtx(idioma.Con(context.Background(), string(idioma.ES)), st, recs)
}

// rowsOfRecordsCtx es rowsOfRecords en el idioma de ctx.
func rowsOfRecordsCtx(ctx context.Context, st vbase.Status, recs []jigd.Record) []vbase.TrunkRow {
	out := make([]vbase.TrunkRow, 0, len(recs))
	for _, rec := range recs {
		row := vbase.TrunkRow{Tx: rec.Tx, Agent: rec.Agent, Motive: rec.ListedMotive(), Task: rec.Task, Files: rec.Files, At: rec.Time(),
			State: st.StateOfCtx(ctx, rec), IsTip: rec.Tx == st.Tip, IsGreen: st.Green != 0 && rec.Tx == st.Green}
		row.GitAuthor, _ = rec.GitAuthor()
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

// trunkTaskScan es cuántos cambios se miran por página al filtrar por tarea, que jig no sabe filtrar.
const trunkTaskScan = 500

// trunkLog es la lista de cambios de un tronco que no es principal. Agente, tarea y archivo se filtran con lo que da jig; el
// texto, las etiquetas y la revisión viven en el índice de jighub, que es el de principal, y no valen aquí.
func (s *Server) trunkLog(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, name string) {
	ctx, ref, ok := s.scopeTrunk(w, r, ref, name)
	if !ok {
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "tronco", textos.RevisionAgentesTroncoTitulo.T(ctx, name), vbase.Crumb{Label: textos.ComunTronco.T(ctx), Href: ref.Base() + "/tronco"}, vbase.Crumb{Label: name})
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
	vm := vcodigo.TrunkLogVM{Page: pg, Agent: strings.TrimSpace(q.Get("agente"))}
	vm.Task, vm.Path = trunkQuery(r)
	if q.Get("q") != "" {
		vm.Note = textos.RevisionAgentesTroncoSinIndice.T(ctx)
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
			vm.Note, rel = textos.RevisionAgentesTroncoRutaArchivo.T(ctx), ""
		}
		vm.Path = rel
	}
	recs, next, err := s.trunkRecords(ctx, ref.Project, vm, to)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.NextTo = next
	vm.Rows = rowsOfRecordsCtx(ctx, st, recs)
	s.titleTrunk(ctx, ref.Project.ID, vm.Rows)
	vm.MotiveRefs = s.conv.Autolinks(ctx, ref.Project.ID)
	s.render(w, r, http.StatusOK, vcodigo.TrunkLogPageView(vm))
}

// trunkRecords es una página de cambios hasta @to con los filtros de vm, y desde qué @N sigue la siguiente (0: no hay más).
func (s *Server) trunkRecords(ctx context.Context, p store.Project, vm vcodigo.TrunkLogVM, to uint64) ([]jigd.Record, uint64, error) {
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

// ---------- ir a un @N ----------

// goRef lleva a lo escrito en el formulario «Ir a otro cambio» (acepta «@35», «35», «v1@35», «punta», «v1@tip» y un marcador como
// «@produccion» o «v1.4»), conservando la ruta si existe ahí. `?tronco=` dice en qué tronco se escribe un «@35» o un marcador.
func (s *Server) goRef(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	q := r.URL.Query()
	rel, _ := cleanPath(q.Get("ruta"))
	trunk, n, tip, ok := parseTxRef(q.Get("ref"), trunkParam(q.Get("tronco")))
	marker := ""
	if !ok {
		trunk = trunkParam(q.Get("tronco"))
		if marker, ok = parseMarkerRef(q.Get("ref")); !ok {
			s.fail(w, r, http.StatusBadRequest, textos.RevisionAgentesTroncoNoEsNada.T(r.Context()), textos.RevisionAgentesTroncoEscribeNumero.T(r.Context()))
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
		s.fail(w, r, http.StatusNotFound, textos.RevisionAgentesTroncoNoHayN.T(ctx, n), textos.RevisionAgentesTroncoVaEn.T(ctx, st.Tip))
		return
	}
	l := vbase.CodeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: n, AtTip: tip}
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
		if !jigAbsent(err) {
			s.jigdFail(w, r, err)
			return
		}
		rel = vcodigo.ParentDir(rel) // si la ruta no existía en ese @N se sube hasta una carpeta que sí
	}
	http.Redirect(w, r, l.Tree(""), http.StatusSeeOther)
}
