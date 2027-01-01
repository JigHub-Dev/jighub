package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/claves"
	"jighub/internal/db"
	"jighub/internal/jigd"
	"jighub/internal/juntos"
	"jighub/internal/obs"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
	"jighub/internal/zoom"
)

// folderRowPaths son los archivos que se nombran en cada fila de la historia de una carpeta.
const folderRowPaths = 4

const historyPage = 60

// codeHistory lista los @N que tocaron un archivo o una carpeta (el `log --path` de jig), con las ediciones y su motivo.
func (s *Server) codeHistory(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	rel, err := cleanPath(r.PathValue("path"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	trunk, hn, hastaTip, ok := parseTxRef(r.URL.Query().Get("hasta"), "")
	if !ok {
		s.fail(w, r, http.StatusBadRequest, textos.CodigoVerPuntoNoVale.T(r.Context()), textos.CodigoVerPuntoEjemplo.T(r.Context()))
		return
	}
	filter, wrong := parseHistFilter(r.Context(), r.URL.Query())
	if wrong != "" {
		s.fail(w, r, http.StatusBadRequest, textos.CodigoVerFiltroNoVale.T(r.Context()), wrong)
		return
	}
	ctx, ref, ok := s.scopeTrunk(w, r, ref, trunk)
	if !ok {
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "codigo", textos.CodigoVerHistoria.T(ctx))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	st := *pg.Status
	upTo := st.Tip
	atTip := true
	if !hastaTip && hn < upTo {
		upTo, atTip = hn, false
	}
	l := vbase.CodeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: upTo, AtTip: atTip}
	pg.MotiveRefs = s.conv.Autolinks(ctx, ref.Project.ID)
	vm := vcodigo.CodeHistoryVM{Page: pg, L: l, Path: rel, Filter: filter}
	vm.Title = textos.CodigoVerHistoriaDe.T(ctx, rel) + " · " + ref.Project.Name
	if rel == "" {
		vm.Title = textos.CodigoVerHistoria.T(ctx) + " · " + ref.Project.Name
	}
	if n, ok := parseJump(r.URL.Query().Get("a")); ok && rel != "" && n > upTo {
		vm.Marked = n
	}
	// Restaurar escribe en principal, también cuando la versión se toma de otro tronco.
	vm.CanRestore = rel != "" && u != nil && !ref.Project.ArchivedAt.Valid && !vbase.CodeClosed(ctx) && !vbase.ReceiveOnly(ctx) && s.can(ctx, u, authz.ProjectPropose, ref)
	if ref.Trunk != "" { // el índice de rutas es el de principal: otro tronco se lee de jig
		s.historyTrunk(ctx, w, r, &vm, st, rel, upTo)
		return
	}
	if !s.ensurePaths(ctx, ref.Project, upTo) {
		vm.Pending = true
		vm.Crumbs = append(vm.Crumbs, vbase.Crumb{Label: textos.CodigoVerCrumbHistoria.T(ctx)})
		s.render(w, r, http.StatusOK, vcodigo.HistoryPageView(vm))
		return
	}
	p := ref.Project
	// La historia entera del proyecto, si tiene más de un capítulo, se abre por capítulos (code_zoom.go); filtrada o desde un
	// punto, en lista.
	if rel == "" && ref.Trunk == "" {
		h, err := zoom.Compartida.Historia(ctx, s.q, ref.Org.Slug, p, upTo)
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.CodigoVerNoHistoria.T(ctx), err.Error())
			return
		}
		vm.Zoomable = len(h.Capitulos) > 1
		if q := r.URL.Query(); hastaTip && !filter.Active() &&
			(q.Get("vista") == "capitulos" || q.Has("capitulo") || vm.Zoomable && q.Get("vista") != "cambios") {
			s.codeHistoryZoom(ctx, w, r, ref, vm, st, upTo, h)
			return
		}
	}
	// ¿archivo o carpeta? Si algún @N tocó exactamente esa ruta, es un archivo; si no, se busca dentro.
	files, err := s.q.FileHistory(ctx, store.FileHistoryParams{ProjectID: p.ID, Path: rel, Tx: int64(upTo), Limit: historyPage + 1})
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.CodigoVerNoHistoria.T(ctx), err.Error())
		return
	}
	switch {
	case rel != "" && len(files) > 0:
		vm.Latest = uint64(files[0].Tx)
		if filter.Active() {
			if files, err = s.filteredFileHistory(ctx, p, rel, upTo, filter); err != nil {
				s.fail(w, r, http.StatusInternalServerError, textos.CodigoVerNoHistoria.T(ctx), err.Error())
				return
			}
		}
		next := uint64(0)
		if len(files) > historyPage {
			next = uint64(files[historyPage-1].Tx) - 1
			files = files[:historyPage]
		}
		vm.NextTo = next
		for i, f := range files {
			row := vcodigo.HistRow{
				Tx: uint64(f.Tx), Op: f.Op, Agent: f.Agent, Motive: f.Motive, Task: f.Task, At: f.LandedAt.Time, Size: f.Size, GitAuthor: f.GitAuthor,
				State: st.StateOfCtx(ctx, indexRecord(f.Tx, f.Kind, f.OfTx, f.DeclaredAt)),
			}
			if f.OfTx != nil {
				row.RevertOf = uint64(*f.OfTx)
			}
			if f.Human != nil {
				row.Human = *f.Human
			}
			switch {
			case filter.Active(): // la fila de abajo no es la versión anterior: «Qué cambió» mira justo ese @N
				row.Prev = row.Tx - 1
			case i+1 < len(files):
				row.Prev = uint64(files[i+1].Tx)
			}
			vm.Rows = append(vm.Rows, row)
		}
		if atTip && !filter.Active() {
			vm.Together = s.changesWith(ctx, p, rel, upTo, l)
		}
	default:
		prefix := ""
		if rel != "" {
			prefix = rel + "/"
		}
		limit := int32(historyPage + 1)
		if filter.Active() {
			limit = 1 // solo para saber si la carpeta existe
		}
		dirs, err := s.q.DirHistory(ctx, store.DirHistoryParams{ProjectID: p.ID, Column2: prefix, Tx: int64(upTo), Limit: limit})
		if err == nil && filter.Active() {
			if len(dirs) == 0 && rel != "" {
				vm.Filter = vcodigo.HistFilter{} // la ruta no existe: se dice eso, no que los filtros no encontraron nada
			} else {
				dirs, err = s.filteredDirHistory(ctx, p, prefix, upTo, filter)
			}
		}
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, textos.CodigoVerNoHistoria.T(ctx), err.Error())
			return
		}
		vm.IsDir = true
		if len(dirs) > historyPage {
			vm.NextTo = uint64(dirs[historyPage-1].Tx) - 1
			dirs = dirs[:historyPage]
		}
		for _, d := range dirs {
			row := vcodigo.HistRow{
				Tx: uint64(d.Tx), Agent: d.Agent, Motive: d.Motive, Task: d.Task, At: d.LandedAt.Time, Files: int(d.Files), GitAuthor: d.GitAuthor,
				State: st.StateOfCtx(ctx, indexRecord(d.Tx, d.Kind, d.OfTx, d.DeclaredAt)),
			}
			if d.OfTx != nil {
				row.RevertOf = uint64(*d.OfTx)
			}
			if d.Human != nil {
				row.Human = *d.Human
			}
			vm.Rows = append(vm.Rows, row)
		}
	}
	vm.De = titleListed(ctx, s, p.ID, vm.Rows, histTx, histMotive)
	s.signHist(ctx, p.ID, vm.Rows)
	vm.Total = len(vm.Rows)
	if rel != "" && vm.IsDir {
		txs := make([]int64, len(vm.Rows))
		for i, row := range vm.Rows {
			txs[i] = int64(row.Tx)
		}
		if vm.Touched, err = autoria.TouchedPaths(ctx, s.pool, p.ID, txs, rel, folderRowPaths); err != nil {
			s.logErr(r, err) // la historia se enseña igual, sin los nombres
		}
	}
	if rel != "" && !filter.Active() && s.isMember(ctx, p, u) {
		if f, err := s.jd.Folders(ctx, p.JigdProject); err != nil {
			s.logErr(r, err) // la historia se enseña igual, sin esta línea
		} else {
			vm.Busy = autoria.InProgress(f.Folders, rel)
			for i := range vm.Busy {
				vm.Busy[i].Task = claves.Redact(vm.Busy[i].Task)
			}
		}
	}
	if rel != "" && !filter.Active() && len(vm.Rows) > 0 {
		if vm.Authors, err = autoria.PathAuthors(ctx, s.pool, p.ID, rel, int64(upTo)); err != nil {
			s.logErr(r, err) // la historia se enseña igual, sin esta línea
		}
	}
	if rel != "" && !vm.IsDir && !filter.Active() && len(vm.Rows) > 0 {
		if vm.Former, err = autoria.FormerNames(ctx, s.q, p.ID, rel, upTo, func(ctx context.Context, tx uint64, path string) (jigd.Diff, error) {
			return s.fileDiff(ctx, ref, tx, path)
		}); err != nil {
			s.logErr(r, err) // la historia se enseña igual, sin esta línea
		}
		s.withFormerNames(ctx, r, p, &vm)
	}
	gone := len(vm.Rows) > 0 && vm.Rows[0].Op == "delete"
	if vm.IsDir && rel != "" && len(vm.Rows) > 0 { // una carpeta que ya no está puede haber cambiado de nombre
		_, err := s.folderHead(ctx, p, upTo, rel)
		gone = errors.Is(err, os.ErrNotExist)
	}
	if rel != "" && !filter.Active() && gone {
		cctx, cancel := context.WithTimeout(ctx, lostBudget)
		defer cancel()
		if f := s.whatBecameOf(cctx, p, "", rel, upTo); f.MovedTo != "" {
			vm.MovedTo, vm.MovedIn = f.MovedTo, f.RemovedIn
		}
	}
	s.fillGit(ctx, ref.Project, vm.Rows)
	if rel != "" {
		crumbs := s.pathCrumbs(l, rel, true)
		if !vm.IsDir {
			crumbs[len(crumbs)-1].Href = l.File(rel)
		}
		vm.Crumbs = append(vm.Crumbs, crumbs...)
		vm.Crumbs = append(vm.Crumbs, vbase.Crumb{Label: textos.CodigoVerCrumbHistoria.T(ctx)})
		if u != nil && u.Kind != "agent" && !vm.None() {
			if paths, err := s.pathWatches().List(ctx, p.ID, u.ID); err != nil {
				s.logErr(r, err) // la historia se enseña igual, sin el botón
			} else {
				vm.CanWatch, vm.Watching = true, slices.Contains(paths, rel)
			}
		}
	}
	s.render(w, r, http.StatusOK, vcodigo.HistoryPageView(vm))
}

// withFormerNames completa la historia de un archivo renombrado: la fila del renombre lo dice (el índice la apunta como alta) y
// «quién ha trabajado aquí» cuenta también lo que se hizo con los nombres de antes.
func (s *Server) withFormerNames(ctx context.Context, r *http.Request, p store.Project, vm *vcodigo.CodeHistoryVM) {
	for _, f := range vm.Former {
		for i := range vm.Rows {
			if vm.Rows[i].Tx == f.Tx && vm.Rows[i].Op == "add" {
				vm.Rows[i].Op, vm.Rows[i].RenamedFrom = "rename", f.From
			}
		}
		before, err := autoria.PathAuthors(ctx, s.pool, p.ID, f.From, int64(f.Tx)-1)
		if err != nil {
			s.logErr(r, err) // la historia se enseña igual, con los del nombre de ahora
			return
		}
		vm.Authors = autoria.MergeAuthors(vm.Authors, before, f.From)
	}
}

func ofPtr(v *int64) *uint64 {
	if v == nil {
		return nil
	}
	n := uint64(*v)
	return &n
}

// ---------- comparar ----------

// compareGo lleva del formulario «Comparar @A con @B» a la página del rango. Sin los dos puntos (se entra a /comparar a mano o
// se deja un campo mal) enseña el formulario, con el último cambio ya puesto.
func (s *Server) compareGo(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	q := r.URL.Query()
	trunk := trunkParam(q.Get("tronco")) // el tronco en el que se escribieron los dos @N; "" es principal
	de, hasta := strings.TrimSpace(q.Get("de")), strings.TrimSpace(q.Get("a"))
	rel := strings.TrimSpace(q.Get("ruta"))
	a, okA := parseJump(de)
	b, okB := parseJump(hasta)
	if de == "0" || de == "@0" {
		a, okA = 0, true
	}
	if okA && okB {
		dest := ref.Base() + "/comparar/" + vbase.RangeSeg(trunk, a, b)
		if rel != "" {
			dest += "?ruta=" + vcodigo.EscQuery(rel)
		}
		http.Redirect(w, r, dest, http.StatusSeeOther)
		return
	}
	ctx, ref, ok := s.scopeTrunk(w, r, ref, trunk)
	if !ok {
		return
	}
	// Un marcador vale por su @N, como al comparar dos etiquetas: «@v1.0» y «@produccion».
	for _, side := range []struct {
		text string
		N    *uint64 `json:"-"`
		ok   *bool
	}{{de, &a, &okA}, {hasta, &b, &okB}} {
		name, named := parseMarkerRef(side.text)
		if *side.ok || !named {
			continue
		}
		m, _, found, err := s.findMarker(ctx, ref.Project, name)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		if found {
			*side.N, *side.ok = m.Tx, true
		}
	}
	if okA && okB {
		dest := ref.Base() + "/comparar/" + vbase.RangeSeg(trunk, a, b)
		if rel != "" {
			dest += "?ruta=" + vcodigo.EscQuery(rel)
		}
		http.Redirect(w, r, dest, http.StatusSeeOther)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "tronco", textos.CodigoVerComparar.T(ctx), vbase.Crumb{Label: textos.CodigoVerComparar.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.Title = textos.CodigoVerComparar.T(ctx) + " · " + ref.Project.Name
	vm := vcodigo.ComparePickVM{Page: pg, Base: ref.Base(), De: de, A: hasta, Path: rel}
	status := http.StatusOK
	if de != "" || hasta != "" {
		status = http.StatusBadRequest
		vm.Error = textos.CodigoVerEscribeDosPuntos.T(ctx)
	} else if tip := pg.Status.Tip; tip > 0 {
		vm.De, vm.A = "@"+strconv.FormatUint(tip-1, 10), "@"+strconv.FormatUint(tip, 10)
	}
	s.render(w, r, status, vcodigo.ComparePickView(vm))
}

const compareChanges = 80

// El recuento de un rango grande lo calcula jig y la primera vez puede tardar segundos: la página lo espera compareWait y, si
// no llegó, sale sin él; la petición de la cabecera (?resumen=1) espera hasta compareWaitPoll y vuelve a pedir.
const (
	compareWait     = 150 * time.Millisecond
	compareWaitPoll = 20 * time.Second
)

// within ejecuta load y espera su resultado como mucho d; load sigue aunque no se le espere.
func within[T any](d time.Duration, load func() (T, error)) (val T, done bool, err error) {
	type res struct {
		val T
		err error
	}
	ch := make(chan res, 1)
	go func() {
		var out res
		defer func() { ch <- out }()
		defer obs.Rescue("web.historia", &out.err)
		out.val, out.err = load()
	}()
	select {
	case r := <-ch:
		return r.val, true, r.err
	case <-time.After(d):
		return val, false, nil
	}
}

// codeCompare compara dos puntos del tronco: diff neto (totales y archivos) y la lista de cambios que quedaron entre ellos.
// Con ?ruta= compara solo esa ruta (un archivo entre dos @N).
func (s *Server) codeCompare(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if spec, ext, ok := cutPatch(r.PathValue("range")); ok { // parche.go
		s.comparePatch(w, r, ref, spec, ext)
		return
	}
	if from, to, ok := parseCrossRange(r.PathValue("range")); ok { // comparar_troncos.go
		s.codeCompareCross(w, r, ref, u, from, to)
		return
	}
	trunk, a, b, ok := parseRangeT(r.PathValue("range"))
	if !ok {
		s.fail(w, r, http.StatusBadRequest, textos.CodigoVerRangoMalo.T(r.Context()), textos.CodigoVerRangoEjemplo.T(r.Context()))
		return
	}
	ctx, ref, ok := s.scopeTrunk(w, r, ref, trunk)
	if !ok {
		return
	}
	rel, err := cleanPath(r.URL.Query().Get("ruta"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	swapped := false
	if a > b {
		a, b, swapped = b, a, true
	}
	pg, err := s.projectPage(ctx, ref, u, "tronco", textos.CodigoVerCompararRango.T(ctx, a, b),
		vbase.Crumb{Label: textos.ComunTronco.T(ctx), Href: ref.TroncoHref(0)}, vbase.Crumb{Label: "@" + strconv.FormatUint(a, 10) + "..@" + strconv.FormatUint(b, 10)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if b > pg.Status.Tip {
		s.fail(w, r, http.StatusNotFound, textos.CodigoVerPuntoFuturo.T(ctx, b), textos.CodigoVerTroncoVaEn.T(ctx, pg.Status.Tip))
		return
	}
	p := ref.Project
	pg.MotiveRefs = s.conv.Autolinks(ctx, p.ID)
	vm := vcodigo.CompareVM{Page: pg, Base: ref.Base(), A: a, B: b, Path: rel, Swapped: swapped}
	if rel != "" {
		vm.Title = rel + " · @" + strconv.FormatUint(a, 10) + "..@" + strconv.FormatUint(b, 10)
	}
	resumen := r.URL.Query().Get("resumen") == "1"
	wait := compareWait
	if resumen {
		wait = compareWaitPoll
	}
	zonesKey, zonesNote := s.rangeZonePlan(ctx, p)
	key := "cmpstat:" + s.ambito(ctx, p) + ":" + strconv.FormatUint(a, 10) + ":" + strconv.FormatUint(b, 10) + ":" + rel + ":" + zonesKey
	d, counted, err := within(wait, func() (rangeStat, error) {
		return memoFixed(s.cache, key, func() (rangeStat, error) {
			return s.compareStat(ctx, p, a, b, rel, zonesKey != "")
		})
	})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Added, vm.Removed, vm.NFiles = d.Added, d.Removed, d.Matching
	vm.Zones = d.Zones
	vm.Zones.Pending = !counted && zonesKey != ""
	if a != b && zonesNote != "" {
		vm.Zones.Note = zonesNote
	}
	if rel != "" {
		for _, f := range d.Files {
			vm.IsDir = vm.IsDir || strings.HasPrefix(f.Path, rel+"/") || strings.HasPrefix(f.OldPath, rel+"/")
			if f.Path == rel || f.OldPath == rel {
				vm.Added, vm.Removed = f.Added, f.Removed
			}
		}
	}
	vm.Src = ref.Base() + "/diff-rango/" + vbase.RangeSeg(ref.Trunk, a, b)
	if rel != "" {
		vm.Src += "?ruta=" + vcodigo.EscQuery(rel)
	}
	// cada=linea: aquí las añadidas son de cambios distintos y la isla no comparte una respuesta entre ellas.
	vm.Why = ref.Base() + "/diff-rango/" + vbase.RangeSeg(ref.Trunk, a, b) + "/motivo.json?archivo={path}&linea={line}&lado={side}&cada=linea"
	if a < b {
		vm.Analysis = s.analysisDiffHref(ctx, ref, u, ref.Base()+"/diff-rango/"+vbase.RangeSeg(ref.Trunk, a, b))
	}
	if !counted {
		vm.Poll = ref.Base() + "/comparar/" + vbase.RangeSeg(ref.Trunk, a, b) + "?resumen=1"
		if rel != "" {
			vm.Poll += "&ruta=" + vcodigo.EscQuery(rel)
		}
	}
	changes, total, err := s.rangeChanges(ctx, p, *pg.Status, a, b, rel)
	vm.PathsPending = errors.Is(err, errPathsPending)
	if err == nil {
		vm.Changes, vm.NChanges = changes, total
		vm.MoreHidden = total - int64(len(changes))
	}
	if resumen {
		s.render(w, r, http.StatusOK, vcodigo.CompareResumen(vm))
		return
	}
	s.render(w, r, http.StatusOK, vcodigo.ComparePageView(vm))
}

// rangeHead es lo que se guarda del recuento de un rango: las cifras (Matching, cuántos archivos cambiaron) y los primeros
// archivos. La lista entera de un rango enorme no cabe en la memoria de la web, y sin guardarla jig lo volvía a contar en cada
// visita. Las zonas se miran antes, sobre la lista entera (compareStat).
func rangeHead(d jigd.Diff) jigd.Diff {
	d.Matching = max(d.Matching, len(d.Files))
	d.Files = slices.Clone(d.Files[:min(len(d.Files), maxZoneChecks+1)])
	return d
}

// rangeListed es cuántos cambios de la historia de una ruta se leen para un rango.
const rangeListed = 1000

// rangeChanges lista los cambios entre @A (excluido) y @B (incluido); con ruta, solo los que la tocaron.
func (s *Server) rangeChanges(ctx context.Context, p store.Project, st vbase.Status, a, b uint64, rel string) ([]vbase.TrunkRow, int64, error) {
	if jigd.TrunkOf(ctx) != "" { // el índice de cambios es el de principal
		return s.rangeChangesTrunk(ctx, p, st, a, b, rel)
	}
	_ = s.refreshInline(ctx, p, b)
	var rows []store.TrunkIndex
	var total int64
	if rel != "" {
		if !s.ensurePaths(ctx, p, b) {
			return nil, 0, errPathsPending // sin el índice, la lista saldría sin filtrar por la ruta
		}
		hist, err := s.q.FileHistory(ctx, store.FileHistoryParams{ProjectID: p.ID, Path: rel, Tx: int64(b), Limit: rangeListed})
		if err != nil {
			return nil, 0, err
		}
		var txs []int64
		for _, h := range hist {
			if uint64(h.Tx) > a {
				txs = append(txs, h.Tx)
			}
		}
		if len(hist) == 0 { // no es un archivo: los cambios que tocaron algo de la carpeta
			dir, err := s.q.DirHistory(ctx, store.DirHistoryParams{ProjectID: p.ID, Column2: rel + "/", Tx: int64(b), Limit: rangeListed})
			if err != nil {
				return nil, 0, err
			}
			for _, h := range dir {
				if uint64(h.Tx) > a {
					txs = append(txs, h.Tx)
				}
			}
		}
		total = int64(len(txs))
		if len(txs) == rangeListed { // puede haber más de los que se leyeron: se cuentan
			if len(hist) > 0 {
				total, err = s.q.CountFileRange(ctx, store.CountFileRangeParams{ProjectID: p.ID, Path: rel, AfterTx: int64(a), Tx: int64(b)})
			} else {
				total, err = s.q.CountDirRange(ctx, store.CountDirRangeParams{ProjectID: p.ID, Prefix: rel + "/", AfterTx: int64(a), Tx: int64(b)})
			}
			if err != nil {
				return nil, 0, err
			}
		}
		if len(txs) > compareChanges {
			txs = txs[:compareChanges]
		}
		recs, err := s.records(ctx, p, txs)
		if err != nil {
			return nil, 0, err
		}
		for _, tx := range txs {
			rows = append(rows, recs[tx])
		}
	} else {
		var err error
		rows, err = s.q.ListTrunkBetween(ctx, store.ListTrunkBetweenParams{ProjectID: p.ID, Tx: int64(a), Tx_2: int64(b), Limit: compareChanges})
		if err != nil {
			return nil, 0, err
		}
		total, err = s.countRange(ctx, p, a, b)
		if err != nil {
			return nil, 0, err
		}
	}
	out := make([]vbase.TrunkRow, 0, len(rows))
	for _, r := range rows {
		rec := indexRecord(r.Tx, r.Kind, r.OfTx, r.DeclaredAt)
		row := vbase.TrunkRow{Tx: rec.Tx, Agent: r.Agent, GitAuthor: r.GitAuthor, Motive: r.Motive, Task: r.Task, Files: int(r.Files), At: r.LandedAt.Time,
			State: st.StateOfCtx(ctx, rec), IsTip: rec.Tx == st.Tip, IsGreen: rec.Tx == st.Green}
		if r.OfTx != nil {
			row.RevertOf = uint64(*r.OfTx)
		}
		out = append(out, row)
	}
	s.titleTrunk(ctx, p.ID, out)
	s.signTrunk(ctx, p.ID, out)
	return out, total, nil
}

// countRange cuenta los cambios de (a, b]. Con el índice ya en b el número no cambia: el de un rango grande se guarda.
func (s *Server) countRange(ctx context.Context, p store.Project, a, b uint64) (int64, error) {
	count := func() (int64, error) {
		return s.q.CountTrunkRange(ctx, store.CountTrunkRangeParams{ProjectID: p.ID, Tx: int64(a), Tx_2: int64(b)})
	}
	if b <= a+compareChanges {
		return count()
	}
	if state, err := s.q.GetIndexState(ctx, p.ID); err != nil || uint64(state.IndexedTip) < b {
		return count()
	}
	return memoFixed(s.cache, "cmpcount:"+s.llave(ctx, p)+":"+strconv.FormatUint(a, 10)+":"+strconv.FormatUint(b, 10), count)
}

// codeCompareJSON entrega el diff de un rango para la isla del diff; un rango entre @N ya entrados es inmutable.
func (s *Server) codeCompareJSON(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if from, to, ok := parseCrossRange(r.PathValue("range")); ok {
		s.codeCompareCrossJSON(w, r, ref, from, to)
		return
	}
	trunk, a, b, ok := parseRangeT(r.PathValue("range"))
	if !ok || a > b {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.CodigoVerRangoInvalido.T(r.Context())})
		return
	}
	ctx, ref, ok := s.scopeTrunk(w, r, ref, trunk)
	if !ok || s.colourOff(w, r) {
		return
	}
	rel, err := cleanPath(r.URL.Query().Get("ruta"))
	if err != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.CodigoVerRutaInvalida.T(r.Context())})
		return
	}
	file, err := cleanPath(r.URL.Query().Get("archivo"))
	if err != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": textos.CodigoVerRutaInvalida.T(r.Context())})
		return
	}
	p := ref.Project
	st, err := s.loadStatus(ctx, p)
	if err != nil || b > st.Tip {
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.CodigoVerPuntoNoExiste2.T(ctx)})
		return
	}
	if r.URL.Query().Get("imagen") != "" {
		s.imageDiffJSON(ctx, w, r, ref, a, b, file)
		return
	}
	if r.URL.Query().Get("celdas") != "" {
		s.cellsDiffJSON(ctx, w, r, ref, a, b, file)
		return
	}
	d, err := memo(s.cache, "cmpdiff:"+s.ambito(ctx, p)+":"+strconv.FormatUint(a, 10)+":"+strconv.FormatUint(b, 10)+":"+rel+":"+file, forever, func() (jigd.Diff, error) {
		if file != "" {
			return s.jd.DiffPath(ctx, p.JigdProject, jigd.RangeSpec(a, b), file)
		}
		return s.jd.DiffLight(ctx, p.JigdProject, jigd.RangeSpec(a, b), rel)
	})
	if err != nil {
		if jigd.IsNotFound(err) {
			s.writeJSON(w, http.StatusNotFound, map[string]string{"error": textos.CodigoVerNoEstaEnProyecto.T(ctx)})
			return
		}
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": ownFault(ctx, textos.CodigoVerSinDiff.T(ctx), err)})
		return
	}
	cache := cacheSoloPublico(p, "private, max-age=86400")
	if wantsColour(r) && file != "" {
		f := fileOf(d, file)
		s.writeColour(w, ctx, cache, file, f.OldPath, f.Diff)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", cache)
	_ = diffJSON(w, d, s.symDiff(p).HunkContext(ctx, p, b))
}

// fillGit pone en cada fila la confirmación Git de su @N, si el espejo ya la exportó. Es un dato que cambia (hoy no hay, mañana sí),
// así que se guarda pocos segundos. Si el espejo no responde, la historia sale sin esa marca.
func (s *Server) fillGit(ctx context.Context, p store.Project, rows []vcodigo.HistRow) {
	if len(rows) == 0 {
		return
	}
	lo, hi := rows[0].Tx, rows[0].Tx
	for _, r := range rows {
		lo, hi = min(lo, r.Tx), max(hi, r.Tx)
	}
	key := "git:" + s.llave(ctx, p) + ":" + strconv.FormatUint(lo, 10) + ":" + strconv.FormatUint(hi, 10)
	entries, err := memo(s.cache, key, 20*time.Second, func() ([]jigd.GitCommit, error) {
		return s.jd.GitCommits(ctx, p.JigdProject, lo, hi)
	})
	if err != nil {
		return
	}
	commit := make(map[uint64]string, len(entries))
	for _, e := range entries {
		if e.Exported && e.Commit != nil {
			commit[e.Tx] = *e.Commit
		}
	}
	for i := range rows {
		if c := commit[rows[i].Tx]; c != "" {
			rows[i].Git = c[:min(len(c), 7)]
		}
	}
}

// togetherShown son los que caben en la historia; la API y MCP dan más.
const togetherShown = 5

// changesWith es un añadido: si falla, la historia sale sin él.
func (s *Server) changesWith(ctx context.Context, p store.Project, path string, tx uint64, l vbase.CodeLinks) (out []vcodigo.TogetherVM) {
	res, err := juntos.With(rls.WithOrg(ctx, p.OrgID), s.pool, juntos.Query{Project: p.ID, Paths: []string{path}, Tx: tx, Limit: togetherShown})
	if err != nil {
		slog.WarnContext(ctx, "no se pudo ver qué cambia junto", "proyecto", p.Slug, "error", err)
		return nil
	}
	for _, f := range res.Files {
		out = append(out, vcodigo.TogetherVM{Path: f.Path, Href: l.History(f.Path),
			Times: textos.CodigoVerDeCambios.T(ctx, f.Together, f.Of)})
	}
	return out
}

// missingFrom dice qué suele entrar con unos archivos y esta vez no va. Se mira la historia hasta upTo y se exige costumbre:
// tres veces o más y en 6 de cada 10 cambios del archivo con el que va.
func (s *Server) missingFrom(ctx context.Context, p store.Project, upTo uint64, paths []string, l vbase.CodeLinks) (out []vbase.MissingVM) {
	if upTo == 0 || len(paths) == 0 || len(paths) > juntos.MaxPaths {
		return nil
	}
	// Lo normal es que el índice esté al día; ponerlo al día va fuera del lote de quien llama (db.Sola).
	if st, err := s.q.GetIndexState(ctx, p.ID); (err != nil || uint64(st.TouchTip) < upTo) && !s.ensurePaths(db.Sola(ctx), p, upTo) {
		return nil
	}
	res, err := juntos.With(rls.WithOrg(ctx, p.OrgID), db.Joined{Pool: s.pool}, juntos.Query{Project: p.ID, Paths: paths, Tx: upTo, Min: 3, Share: 60, Limit: togetherShown})
	if err != nil {
		slog.WarnContext(ctx, "no se pudo ver qué suele ir con el cambio", "proyecto", p.Slug, "error", err)
		return nil
	}
	for _, f := range res.Files {
		out = append(out, vbase.MissingVM{Path: f.Path, Href: l.History(f.Path), With: f.With,
			Note: textos.CodigoVerDeVeces.T(ctx, f.Together, f.Of)})
	}
	return out
}
