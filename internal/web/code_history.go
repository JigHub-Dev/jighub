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
	"jighub/internal/escritura"
	"jighub/internal/jigd"
	"jighub/internal/juntos"
	"jighub/internal/obs"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// HistRow es una fila de la historia de un archivo o carpeta.
type HistRow struct {
	Tx       uint64
	Op       string
	Agent    string
	Motive   string
	Task     string
	At       time.Time
	State    TxState
	Files    int    // en una carpeta: cuántos archivos suyos tocó
	Size     int64  // en un archivo: tamaño tras el cambio
	Prev     uint64 // @N anterior que tocó la ruta (0 si es el primero); sirve para comparar
	RevertOf uint64
	Git      string // confirmación Git del espejo (abreviada), vacía si todavía no la exportó
	Human    string // la persona detrás del cambio, como la declaró jig
}

// CodeHistoryVM es el dato de la historia de una ruta.
type CodeHistoryVM struct {
	Page
	L       codeLinks
	Path    string
	IsDir   bool
	Rows    []HistRow
	NextTo  uint64
	Total   int // filas leídas (para el encabezado)
	Pending bool
	Note    string // lo que no se pudo leer (en otro tronco, la historia de una carpeta); sustituye a la lista
	// NoteHref: la misma historia en principal, cuando Note dice que solo se lee allí.
	NoteHref string
	// CanRestore: quien mira puede dejar el archivo como estaba en una versión de la lista (code_restaurar.go).
	CanRestore bool
	Filter     histFilter
	// Marked es la versión «hasta» que se eligió en una página más nueva y se trae para compararla con una de esta.
	Marked uint64
	Latest uint64 // en un archivo, el último @N que lo tocó aunque los filtros no lo enseñen
	// CanWatch: quien mira es una persona y la ruta es de principal; Watching, que ya la sigue (avisos_ruta.go).
	CanWatch, Watching bool
	// Authors: quién hizo más cambios en la ruta (principal, sin filtros).
	Authors []autoria.PathAuthor
	// Busy: quién la está cambiando sin haber entrado (principal, sin filtros, solo miembros).
	Busy []autoria.BusyPath
	// Former: cómo se llamaba antes el archivo (principal, sin filtros).
	Former []autoria.Rename
	// MovedTo: adónde se movió el archivo que ya no está en esta ruta, y en qué @N.
	MovedTo string
	MovedIn uint64
	// Together: lo que suele cambiar junto con el archivo (principal, desde la punta y sin filtros).
	Together []TogetherVM
	// Touched: en una carpeta de principal, los primeros archivos de ella que tocó cada @N de la lista.
	Touched map[uint64]autoria.Touched
}

// folderRowPaths son los archivos que se nombran en cada fila de la historia de una carpeta.
const folderRowPaths = 4

// seenAgents y seenPeople son los agentes y las personas de las filas, sin repetir.
func (vm CodeHistoryVM) seenAgents() []string {
	return vm.seen(func(r HistRow) string { return r.Agent })
}
func (vm CodeHistoryVM) seenPeople() []string {
	return vm.seen(func(r HistRow) string { return r.Human })
}

func (vm CodeHistoryVM) seen(name func(HistRow) string) (out []string) {
	done := map[string]bool{"": true}
	for _, r := range vm.Rows {
		if n := name(r); !done[n] {
			done[n] = true
			out = append(out, n)
		}
	}
	return out
}

// pickable dice si la lista deja marcar dos versiones para compararlas: la historia de un archivo o de una carpeta con al menos dos a la vista.
func (vm CodeHistoryVM) pickable() bool {
	// En una página de cambios antiguos basta con una fila: la otra versión puede ser la de ahora.
	return vm.Path != "" && (len(vm.Rows) > 1 || len(vm.Rows) == 1 && !vm.L.AtTip)
}

// restorable dice si la fila i ofrece restaurar: un archivo o una carpeta como en ese @N, que no sea ya lo de la punta.
func (vm CodeHistoryVM) restorable(row HistRow) bool {
	return vm.CanRestore && row.Op != "delete" && !(vm.L.AtTip && row.Tx == vm.Latest)
}

// restoreLink abre la restauración de esa fila. En otro tronco lo que se hace es traer su versión a principal.
func (vm CodeHistoryVM) restoreLink(tx uint64) string {
	if vm.L.Trunk != "" {
		return restoreFromHref(vm.L.Base, vm.L.Trunk, vm.Path, tx)
	}
	return restoreHref(vm.L.Base, vm.Path, tx)
}

func (vm CodeHistoryVM) restoreText() string {
	if vm.L.Trunk != "" {
		return "Traer a principal"
	}
	return "Restaurar"
}

// folderFromHref trae a principal la carpeta como está en el tronco que se mira, en el @N de la página; "" si no toca.
func (vm CodeHistoryVM) folderFromHref() string {
	if !vm.CanRestore || !vm.IsDir || vm.L.Trunk == "" || vm.L.Tx == 0 {
		return ""
	}
	return restoreFromHref(vm.L.Base, vm.L.Trunk, vm.Path, vm.L.Tx)
}

func (vm CodeHistoryVM) restoreLabel(tx uint64) string {
	if vm.L.Trunk != "" {
		return "Traer a principal la versión de " + escritura.Point(vm.L.Trunk, tx)
	}
	if vm.IsDir {
		return "Restaurar la carpeta como en " + at(tx)
	}
	return "Restaurar la versión de " + at(tx)
}

// defaultFrom es la fila que viene marcada como «desde»: la segunda, o la primera si el «hasta» viene de otra página.
func (vm CodeHistoryVM) defaultFrom() int {
	if vm.Marked > 0 {
		return 0
	}
	return 1
}

// searchOlder es la dirección a la que se envía el formulario de comparar para seguir buscando más atrás (la consulta la
// ponen sus campos).
func (vm CodeHistoryVM) searchOlder() string {
	href, _, _ := strings.Cut(vm.unfilteredHref(), "?")
	return href
}

// filterFields son los filtros puestos como campos de ese formulario; /comparar no los mira.
func (vm CodeHistoryVM) filterFields() (out [][2]string) {
	f := vm.Filter
	for _, kv := range [][2]string{{"agente", f.Agente}, {"persona", f.Persona}, {"desde", f.Desde}, {"hasta_dia", f.HastaDia}} {
		if kv[1] != "" {
			out = append(out, kv)
		}
	}
	return out
}

const historyPage = 60

// none: se buscó una ruta que ningún cambio tocó; no hay archivo ni carpeta que ofrecer.
func (vm CodeHistoryVM) none() bool {
	return vm.Path != "" && len(vm.Rows) == 0 && vm.Note == "" && !vm.Pending && !vm.Filter.Active()
}

// codeHistory lista los @N que tocaron un archivo o una carpeta (el `log --path` de jig), con las ediciones y su motivo.
func (s *Server) codeHistory(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	rel, err := cleanPath(r.PathValue("path"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	trunk, hn, hastaTip, ok := parseTxRef(r.URL.Query().Get("hasta"), "")
	if !ok {
		s.fail(w, r, http.StatusBadRequest, "Ese @N no vale", "Usa un número de cambio, por ejemplo ?hasta=@35 (o ?hasta=v1@35 en otro tronco).")
		return
	}
	filter, wrong := parseHistFilter(r.URL.Query())
	if wrong != "" {
		s.fail(w, r, http.StatusBadRequest, "Ese filtro no vale", wrong)
		return
	}
	ctx, ref, ok := s.scopeTrunk(w, r, ref, trunk)
	if !ok {
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "codigo", "Historia")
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
	l := codeLinks{Base: ref.Base(), Trunk: ref.Trunk, Tx: upTo, AtTip: atTip}
	pg.MotiveRefs = s.conv.Autolinks(ctx, ref.Project.ID)
	vm := CodeHistoryVM{Page: pg, L: l, Path: rel, Filter: filter}
	vm.Title = "Historia de " + rel + " · " + ref.Project.Name
	if rel == "" {
		vm.Title = "Historia · " + ref.Project.Name
	}
	if n, ok := parseJump(r.URL.Query().Get("a")); ok && rel != "" && n > upTo {
		vm.Marked = n
	}
	// Restaurar escribe en principal, también cuando la versión se toma de otro tronco.
	vm.CanRestore = rel != "" && u != nil && !ref.Project.ArchivedAt.Valid && !codeClosed(ctx) && s.can(ctx, u, authz.ProjectPropose, ref)
	if ref.Trunk != "" { // el índice de rutas es el de principal: otro tronco se lee de jig
		s.historyTrunk(ctx, w, r, &vm, st, rel, upTo)
		return
	}
	if !s.ensurePaths(ctx, ref.Project, upTo) {
		vm.Pending = true
		vm.Crumbs = append(vm.Crumbs, Crumb{Label: "historia"})
		s.render(w, r, http.StatusOK, historyPageView(vm))
		return
	}
	p := ref.Project
	// ¿archivo o carpeta? Si algún @N tocó exactamente esa ruta, es un archivo; si no, se busca dentro.
	files, err := s.q.FileHistory(ctx, store.FileHistoryParams{ProjectID: p.ID, Path: rel, Tx: int64(upTo), Limit: historyPage + 1})
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la historia", err.Error())
		return
	}
	switch {
	case rel != "" && len(files) > 0:
		vm.Latest = uint64(files[0].Tx)
		if filter.Active() {
			if files, err = s.filteredFileHistory(ctx, p, rel, upTo, filter); err != nil {
				s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la historia", err.Error())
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
			row := HistRow{
				Tx: uint64(f.Tx), Op: f.Op, Agent: f.Agent, Motive: f.Motive, Task: f.Task, At: f.LandedAt.Time, Size: f.Size,
				State: st.stateOf(jigd.Record{Tx: uint64(f.Tx), Kind: jigd.Kind{Type: f.Kind, Of: ofPtr(f.OfTx)}}),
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
				vm.Filter = histFilter{} // la ruta no existe: se dice eso, no que los filtros no encontraron nada
			} else {
				dirs, err = s.filteredDirHistory(ctx, p, prefix, upTo, filter)
			}
		}
		if err != nil {
			s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la historia", err.Error())
			return
		}
		vm.IsDir = true
		if len(dirs) > historyPage {
			vm.NextTo = uint64(dirs[historyPage-1].Tx) - 1
			dirs = dirs[:historyPage]
		}
		for _, d := range dirs {
			row := HistRow{
				Tx: uint64(d.Tx), Agent: d.Agent, Motive: d.Motive, Task: d.Task, At: d.LandedAt.Time, Files: int(d.Files),
				State: st.stateOf(jigd.Record{Tx: uint64(d.Tx), Kind: jigd.Kind{Type: d.Kind, Of: ofPtr(d.OfTx)}}),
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
	s.titleMotives(ctx, p.ID, motiveFields(vm.Rows, histMotive)...)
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
		vm.Crumbs = append(vm.Crumbs, Crumb{Label: "historia"})
		if u != nil && u.Kind != "agent" && !vm.none() {
			if paths, err := s.pathWatches().List(ctx, p.ID, u.ID); err != nil {
				s.logErr(r, err) // la historia se enseña igual, sin el botón
			} else {
				vm.CanWatch, vm.Watching = true, slices.Contains(paths, rel)
			}
		}
	}
	s.render(w, r, http.StatusOK, historyPageView(vm))
}

func ofPtr(v *int64) *uint64 {
	if v == nil {
		return nil
	}
	n := uint64(*v)
	return &n
}

// ---------- comparar ----------

// ComparePickVM es /comparar sin un rango todavía: los dos campos, para elegirlo.
type ComparePickVM struct {
	Page
	Base  string
	De, A string
	Path  string
	Error string
}

// compareGo lleva del formulario «Comparar @A con @B» a la página del rango. Sin los dos puntos (se entra a /comparar a mano o
// se deja un campo mal) enseña el formulario, con el último cambio ya puesto.
func (s *Server) compareGo(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
		dest := ref.Base() + "/comparar/" + rangeSeg(trunk, a, b)
		if rel != "" {
			dest += "?ruta=" + escQuery(rel)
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
		n    *uint64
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
			*side.n, *side.ok = m.Tx, true
		}
	}
	if okA && okB {
		dest := ref.Base() + "/comparar/" + rangeSeg(trunk, a, b)
		if rel != "" {
			dest += "?ruta=" + escQuery(rel)
		}
		http.Redirect(w, r, dest, http.StatusSeeOther)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "tronco", "Comparar", Crumb{Label: "Comparar"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.Title = "Comparar · " + ref.Project.Name
	vm := ComparePickVM{Page: pg, Base: ref.Base(), De: de, A: hasta, Path: rel}
	status := http.StatusOK
	if de != "" || hasta != "" {
		status = http.StatusBadRequest
		vm.Error = "Escribe los dos puntos como número de cambio o marcador, por ejemplo @35 y @produccion."
	} else if tip := pg.Status.Tip; tip > 0 {
		vm.De, vm.A = "@"+strconv.FormatUint(tip-1, 10), "@"+strconv.FormatUint(tip, 10)
	}
	s.render(w, r, status, comparePickView(vm))
}

// CompareVM es el dato de la página de un rango @A..@B.
type CompareVM struct {
	// IsDir: la ruta comparada es una carpeta.
	IsDir bool
	Page
	Base       string
	A, B       uint64
	Path       string
	Swapped    bool
	Added      int
	Removed    int
	NFiles     int
	Changes    []TrunkRow
	NChanges   int64
	MoreHidden int64
	// PathsPending: se pidió una ruta y el índice de rutas no llega a B, así que no hay lista de cambios que mostrar.
	PathsPending bool
	Src          string
	Why          string     // plantilla del motivo por línea (motivo.json)
	Analysis     string     // de dónde salen las líneas marcadas por análisis (analisis_diff.go); vacío: no hay
	Zones        RangeZones // zonas protegidas que tocan los archivos de la comparación (code_zonas_rango.go)
	// Poll: jig todavía está contando el rango; la cabecera lo vuelve a pedir ahí y las cifras y las zonas llegan luego.
	Poll string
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
func (s *Server) codeCompare(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
		s.fail(w, r, http.StatusBadRequest, "No entendimos ese rango", "Escribe dos puntos del tronco así: @35..@42 (o v1@35..42 en otro tronco). El primero puede ser @0 (el árbol vacío).")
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
	pg, err := s.projectPage(ctx, ref, u, "tronco", "Comparar @"+strconv.FormatUint(a, 10)+"..@"+strconv.FormatUint(b, 10),
		Crumb{Label: "Tronco", Href: ref.TroncoHref(0)}, Crumb{Label: "@" + strconv.FormatUint(a, 10) + "..@" + strconv.FormatUint(b, 10)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if b > pg.Status.Tip {
		s.fail(w, r, http.StatusNotFound, "Ese @"+strconv.FormatUint(b, 10)+" todavía no existe", "El tronco va en @"+strconv.FormatUint(pg.Status.Tip, 10)+".")
		return
	}
	p := ref.Project
	pg.MotiveRefs = s.conv.Autolinks(ctx, p.ID)
	vm := CompareVM{Page: pg, Base: ref.Base(), A: a, B: b, Path: rel, Swapped: swapped}
	if rel != "" {
		vm.Title = rel + " · @" + strconv.FormatUint(a, 10) + "..@" + strconv.FormatUint(b, 10)
	}
	resumen := r.URL.Query().Get("resumen") == "1"
	wait := compareWait
	if resumen {
		wait = compareWaitPoll
	}
	zonesKey, zonesNote := s.rangeZonePlan(ctx, p)
	key := "cmpstat:" + scopeKey(ctx, p) + ":" + strconv.FormatUint(a, 10) + ":" + strconv.FormatUint(b, 10) + ":" + rel + ":" + zonesKey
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
	vm.Src = ref.Base() + "/diff-rango/" + rangeSeg(ref.Trunk, a, b)
	if rel != "" {
		vm.Src += "?ruta=" + escQuery(rel)
	}
	// cada=linea: aquí las añadidas son de cambios distintos y la isla no comparte una respuesta entre ellas.
	vm.Why = ref.Base() + "/diff-rango/" + rangeSeg(ref.Trunk, a, b) + "/motivo.json?archivo={path}&linea={line}&lado={side}&cada=linea"
	if a < b {
		vm.Analysis = s.analysisDiffHref(ctx, ref, u, ref.Base()+"/diff-rango/"+rangeSeg(ref.Trunk, a, b))
	}
	if !counted {
		vm.Poll = ref.Base() + "/comparar/" + rangeSeg(ref.Trunk, a, b) + "?resumen=1"
		if rel != "" {
			vm.Poll += "&ruta=" + escQuery(rel)
		}
	}
	changes, total, err := s.rangeChanges(ctx, p, *pg.Status, a, b, rel)
	vm.PathsPending = errors.Is(err, errPathsPending)
	if err == nil {
		vm.Changes, vm.NChanges = changes, total
		vm.MoreHidden = total - int64(len(changes))
	}
	if resumen {
		s.render(w, r, http.StatusOK, compareResumen(vm))
		return
	}
	s.render(w, r, http.StatusOK, comparePageView(vm))
}

// rangeHead es lo que se guarda del recuento de un rango: las cifras (Matching, cuántos archivos cambiaron) y los primeros
// archivos. La lista entera de un rango enorme no cabe en la memoria de la web, y sin guardarla jig lo volvía a contar en cada
// visita. Las zonas se miran antes, sobre la lista entera (compareStat).
func rangeHead(d jigd.Diff) jigd.Diff {
	d.Matching = max(d.Matching, len(d.Files))
	d.Files = slices.Clone(d.Files[:min(len(d.Files), maxZoneChecks+1)])
	return d
}

func escQuery(s string) string {
	return strings.NewReplacer("%", "%25", "&", "%26", "#", "%23", "+", "%2B", " ", "%20", "?", "%3F").Replace(s)
}

// rangeChanges lista los cambios entre @A (excluido) y @B (incluido); con ruta, solo los que la tocaron.
func (s *Server) rangeChanges(ctx context.Context, p store.Project, st Status, a, b uint64, rel string) ([]TrunkRow, int64, error) {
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
		hist, err := s.q.FileHistory(ctx, store.FileHistoryParams{ProjectID: p.ID, Path: rel, Tx: int64(b), Limit: 1000})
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
			dir, err := s.q.DirHistory(ctx, store.DirHistoryParams{ProjectID: p.ID, Column2: rel + "/", Tx: int64(b), Limit: 1000})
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
	out := make([]TrunkRow, 0, len(rows))
	for _, r := range rows {
		rec := jigd.Record{Tx: uint64(r.Tx), Kind: jigd.Kind{Type: r.Kind, Of: ofPtr(r.OfTx)}}
		row := TrunkRow{Tx: rec.Tx, Agent: r.Agent, Motive: r.Motive, Task: r.Task, Files: int(r.Files), At: r.LandedAt.Time,
			State: st.stateOf(rec), IsTip: rec.Tx == st.Tip, IsGreen: rec.Tx == st.Green}
		if r.OfTx != nil {
			row.RevertOf = uint64(*r.OfTx)
		}
		out = append(out, row)
	}
	s.titleMotives(ctx, p.ID, motiveFields(out, trunkMotive)...)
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
	return memoFixed(s.cache, "cmpcount:"+jigKey(p)+":"+strconv.FormatUint(a, 10)+":"+strconv.FormatUint(b, 10), count)
}

// codeCompareJSON entrega el diff de un rango para la isla del diff; un rango entre @N ya entrados es inmutable.
func (s *Server) codeCompareJSON(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if from, to, ok := parseCrossRange(r.PathValue("range")); ok {
		s.codeCompareCrossJSON(w, r, ref, from, to)
		return
	}
	trunk, a, b, ok := parseRangeT(r.PathValue("range"))
	if !ok || a > b {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "rango inválido"})
		return
	}
	ctx, ref, ok := s.scopeTrunk(w, r, ref, trunk)
	if !ok || s.colourOff(w, r) {
		return
	}
	rel, err := cleanPath(r.URL.Query().Get("ruta"))
	if err != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ruta inválida"})
		return
	}
	file, err := cleanPath(r.URL.Query().Get("archivo"))
	if err != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ruta inválida"})
		return
	}
	p := ref.Project
	st, err := s.loadStatus(ctx, p)
	if err != nil || b > st.Tip {
		s.writeJSON(w, http.StatusNotFound, map[string]string{"error": "ese @N todavía no existe"})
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
	d, err := memo(s.cache, "cmpdiff:"+scopeKey(ctx, p)+":"+strconv.FormatUint(a, 10)+":"+strconv.FormatUint(b, 10)+":"+rel+":"+file, forever, func() (jigd.Diff, error) {
		if file != "" {
			return s.jd.DiffPath(ctx, p.JigdProject, jigd.RangeSpec(a, b), file)
		}
		return s.jd.DiffLight(ctx, p.JigdProject, jigd.RangeSpec(a, b), rel)
	})
	if err != nil {
		if jigd.IsNotFound(err) {
			s.writeJSON(w, http.StatusNotFound, map[string]string{"error": "Ese archivo o ese cambio no están en el proyecto."})
			return
		}
		s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": ownFault(ctx, "jig no pudo dar el diff.", err)})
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
	_ = diffJSON(w, d)
}

// fillGit pone en cada fila la confirmación Git de su @N, si el espejo ya la exportó. Es un dato que cambia (hoy no hay, mañana sí),
// así que se guarda pocos segundos. Si el espejo no responde, la historia sale sin esa marca.
func (s *Server) fillGit(ctx context.Context, p store.Project, rows []HistRow) {
	if len(rows) == 0 {
		return
	}
	lo, hi := rows[0].Tx, rows[0].Tx
	for _, r := range rows {
		lo, hi = min(lo, r.Tx), max(hi, r.Tx)
	}
	key := "git:" + jigKey(p) + ":" + strconv.FormatUint(lo, 10) + ":" + strconv.FormatUint(hi, 10)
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

// formerHistoryHref es la historia del nombre de antes, hasta justo antes del renombre.
func formerHistoryHref(base string, n autoria.Rename) string {
	return base + "/historia/" + escPath(n.From) + "?hasta=" + qs(at(n.Tx-1))
}

// TogetherVM es un archivo que suele cambiar junto con el que se mira.
type TogetherVM struct {
	Path, Href string
	Times      string
}

// togetherShown son los que caben en la historia; la API y MCP dan más.
const togetherShown = 5

// changesWith es un añadido: si falla, la historia sale sin él.
func (s *Server) changesWith(ctx context.Context, p store.Project, path string, tx uint64, l codeLinks) (out []TogetherVM) {
	res, err := juntos.With(rls.WithOrg(ctx, p.OrgID), s.pool, juntos.Query{Project: p.ID, Paths: []string{path}, Tx: tx, Limit: togetherShown})
	if err != nil {
		slog.WarnContext(ctx, "no se pudo ver qué cambia junto", "proyecto", p.Slug, "error", err)
		return nil
	}
	for _, f := range res.Files {
		out = append(out, TogetherVM{Path: f.Path, Href: l.History(f.Path),
			Times: strconv.Itoa(f.Together) + " de " + strconv.Itoa(f.Of) + " cambios"})
	}
	return out
}

// MissingVM es un archivo que suele ir con los de un cambio y no está en él.
type MissingVM struct {
	Path, Href string
	With, Note string
}

// missingFrom dice qué suele entrar con unos archivos y esta vez no va. Se mira la historia hasta upTo y se exige costumbre:
// tres veces o más y en 6 de cada 10 cambios del archivo con el que va.
func (s *Server) missingFrom(ctx context.Context, p store.Project, upTo uint64, paths []string, l codeLinks) (out []MissingVM) {
	if upTo == 0 || len(paths) == 0 || len(paths) > juntos.MaxPaths || !s.ensurePaths(ctx, p, upTo) {
		return nil
	}
	res, err := juntos.With(rls.WithOrg(ctx, p.OrgID), s.pool, juntos.Query{Project: p.ID, Paths: paths, Tx: upTo, Min: 3, Share: 60, Limit: togetherShown})
	if err != nil {
		slog.WarnContext(ctx, "no se pudo ver qué suele ir con el cambio", "proyecto", p.Slug, "error", err)
		return nil
	}
	for _, f := range res.Files {
		out = append(out, MissingVM{Path: f.Path, Href: l.History(f.Path), With: f.With,
			Note: strconv.Itoa(f.Together) + " de " + strconv.Itoa(f.Of) + " veces"})
	}
	return out
}
