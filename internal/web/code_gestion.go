package web

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// Renombrar, mover y eliminar archivos y carpetas, y «Nueva carpeta» (docs/CODIGO.md, «Gestión de archivos y carpetas»). No hay otro
// camino de escritura: con `project.land` es un solo `land {base, files}`, con `project.propose` una propuesta, igual que el editor
// (code_edicion.go). El contenido no pasa por ningún cuadro de texto, así que vale para binarios, archivos grandes y no UTF-8.
//
// El formulario guarda el @N con que se abrió y la huella de la lista de archivos que se enseñó (ruta, hash, ejecutable y tamaño). Antes
// de escribir se vuelve a listar en la punta: si algo apareció, cambió o desapareció, no se toca nada y se dice qué rutas.

// Los topes de cada caso son los de la subida (uploadLimits, que sale de lo que anuncia jigd). Aquí solo hasta dónde se recorre una
// carpeta y cuánto se mueve como mucho, porque lo que se mueve pasa por memoria. Eliminar un archivo es una entrada; moverlo, dos.
const (
	webLandMaxEntries = jigd.UploadFiles
	gestionMoveMax    = 32 << 20
	gestionListMax    = 50 // rutas que se enseñan en una lista
	gestionReads      = 8  // lecturas a jig a la vez
	gestionReadTime   = 20 * time.Second
)

// gestionFile es un archivo de lo que se mueve o se elimina.
type gestionFile struct {
	Path string
	Hash string
	Size int64
	Exec bool
}

// gestionSnap es un archivo o una carpeta tal como está en un @N.
type gestionSnap struct {
	Exists  bool
	Dir     bool
	Count   int // archivos (en una carpeta, todos los de dentro)
	Size    int64
	Files   []gestionFile // ordenados por ruta; vacío si TooMany
	Link    string        // el primer enlace simbólico que hay
	TooMany bool          // pasa de webLandMaxEntries: no se recorrió
}

// Stamp es la huella de la lista de archivos.
func (g gestionSnap) Stamp() string {
	h := sha256.New()
	for _, f := range g.Files {
		io.WriteString(h, f.Path+"\x00"+f.Hash+"\x00"+strconv.FormatBool(f.Exec)+"\x00"+strconv.FormatInt(f.Size, 10)+"\n")
	}
	return hex.EncodeToString(h.Sum(nil))
}

// jigAbsent: la ruta no existe (NotFound) o un tramo de ella es un archivo (InvalidArgument).
func jigAbsent(err error) bool {
	var je *jigd.Error
	return jigd.IsNotFound(err) || errors.As(err, &je) && je.Code == "InvalidArgument"
}

func (g *gestionSnap) add(e jigd.TreeEntry) {
	f := gestionFile{Path: e.Path, Size: e.Size, Exec: modeExec(e.Mode)}
	if e.Hash != nil {
		f.Hash = *e.Hash
	}
	if e.Kind == "symlink" && g.Link == "" {
		g.Link = e.Path
	}
	g.Files = append(g.Files, f)
	g.Size += e.Size
}

// gestionSnapshot lee en @tx el archivo o la carpeta de rel con `tree`, que da hash, modo y tamaño sin leer el contenido.
func (s *Server) gestionSnapshot(ctx context.Context, project string, tx uint64, rel string) (gestionSnap, error) {
	ctx, cancel := context.WithTimeout(ctx, gestionReadTime)
	defer cancel()
	parent, err := s.jd.Tree(ctx, project, tx, parentDir(rel))
	if err != nil {
		if jigAbsent(err) {
			return gestionSnap{}, nil
		}
		return gestionSnap{}, err
	}
	i := slices.IndexFunc(parent.Entries, func(e jigd.TreeEntry) bool { return e.Name == path.Base(rel) })
	if i < 0 {
		return gestionSnap{}, nil
	}
	e := parent.Entries[i]
	e.Path = rel
	g := gestionSnap{Exists: true, Dir: e.Kind == "dir"}
	if !g.Dir {
		g.add(e)
		g.Count = 1
		return g, nil
	}
	if e.Files > webLandMaxEntries {
		g.TooMany, g.Count, g.Size = true, e.Files, e.Size
		return g, nil
	}
	for level := []string{rel}; len(level) > 0; {
		trees := make([]jigd.Tree, len(level))
		if err := parallel(len(level), func(i int) (err error) {
			trees[i], err = s.jd.Tree(ctx, project, tx, level[i])
			return err
		}); err != nil {
			return gestionSnap{}, err
		}
		var next []string
		for _, t := range trees {
			for _, c := range t.Entries {
				if c.Kind == "dir" {
					next = append(next, c.Path)
					continue
				}
				g.add(c)
			}
		}
		if len(g.Files) > webLandMaxEntries {
			g.TooMany, g.Count, g.Size, g.Files = true, max(e.Files, len(g.Files)), max(e.Size, g.Size), nil
			return g, nil
		}
		level = next
	}
	slices.SortFunc(g.Files, func(a, b gestionFile) int { return strings.Compare(a.Path, b.Path) })
	g.Count = len(g.Files)
	return g, nil
}

// parallel corre f(0..n-1), gestionReads a la vez, y devuelve el primer error.
func parallel(n int, f func(i int) error) error {
	var (
		wg    sync.WaitGroup
		once  sync.Once
		first error
	)
	sem := make(chan struct{}, gestionReads)
	for i := range n {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			var err error
			func() {
				defer obs.Rescue("web.paralelo", &err)
				err = f(i)
			}()
			if err != nil {
				once.Do(func() { first = err })
			}
		}()
	}
	wg.Wait()
	return first
}

// dentroDe dice si p está dentro de dir sin mirar mayúsculas (dos rutas que solo difieren en ellas chocan en muchos discos).
func dentroDe(p, dir string) bool {
	return strings.HasPrefix(strings.ToLower(p), strings.ToLower(dir)+"/")
}

// destinoLibre dice (en una frase) por qué no se puede escribir en dst en @tx; vacío si se puede. src es la ruta que se mueve y deja
// de existir ("" al crear). Mira cada tramo: que no sea un archivo, que el final no esté ocupado y que ninguno difiera solo en
// mayúsculas de lo que ya hay.
func (s *Server) destinoLibre(ctx context.Context, project string, tx uint64, src, dst string) (string, error) {
	if src != "" && dentroDe(dst, src) {
		return fmt.Sprintf("No puedes mover «%s» dentro de sí mismo.", src), nil
	}
	parts := strings.Split(dst, "/")
	dir := ""
	for i, seg := range parts {
		t, err := s.jd.Tree(ctx, project, tx, dir)
		if err != nil {
			if jigAbsent(err) {
				return "", nil
			}
			return "", err
		}
		var exact, other *jigd.TreeEntry
		for k := range t.Entries {
			e := &t.Entries[k]
			switch {
			case e.Name == seg:
				exact = e
			case strings.EqualFold(e.Name, seg) && (src == "" || path.Join(dir, e.Name) != src):
				other = e
			}
		}
		at := path.Join(dir, seg)
		switch {
		case exact == nil && other != nil:
			return fmt.Sprintf("Ya hay «%s», que solo se diferencia en las mayúsculas: en Windows y macOS chocarían. Usa exactamente ese nombre u otro distinto.", path.Join(dir, other.Name)), nil
		case exact == nil:
			return "", nil // desde aquí la ruta no existe: se crea entera
		case i < len(parts)-1:
			if exact.Kind != "dir" {
				return fmt.Sprintf("«%s» es un archivo, no una carpeta: no se puede crear nada dentro.", at), nil
			}
			dir = at
		case at == src:
			return "", nil
		case exact.Kind == "dir":
			return fmt.Sprintf("Ya hay una carpeta llamada «%s». Elige otro nombre.", at), nil
		default:
			return fmt.Sprintf("Ya existe %s en el tronco. Ábrelo para editarlo o elige otra ruta.", at), nil
		}
	}
	return "", nil
}

// gestionDest: «carpeta/» mete lo que se mueve en esa carpeta sin cambiarle el nombre.
func gestionDest(raw, orig string) (string, error) {
	if len(raw) > 1 && strings.HasSuffix(raw, "/") {
		raw += path.Base(orig)
	}
	return checkEditPath(raw)
}

// movedTo es la ruta nueva de un archivo cuando orig pasa a ser dest.
func movedTo(file, orig, dest string) string { return dest + strings.TrimPrefix(file, orig) }

// gestionTope dice por qué la web no puede hacer esto de una vez; vacío si puede. Se enseña antes del formulario.
func gestionTope(g gestionSnap, rel string, move, direct bool, l UploadLimits) string {
	maxEntries, per, verb := l.Files, 1, "eliminan"
	maxBytes := min(l.Bytes, gestionMoveMax)
	if move {
		per, verb = 2, "mueven"
	}
	switch {
	case g.Count*per > maxEntries:
		return fmt.Sprintf("«%s» tiene %d archivos y por la web se %s hasta %d de una vez. Hazlo por partes (una subcarpeta cada vez) o con jig.", rel, g.Count, verb, maxEntries/per)
	case g.Link != "":
		return fmt.Sprintf("«%s» es un enlace simbólico y la web no los mueve ni los elimina. Hazlo con jig.", g.Link)
	case move && g.Size > maxBytes:
		how := "Muévelo con jig."
		if g.Dir {
			how = "Muévela por partes o con jig."
		}
		return fmt.Sprintf("«%s» pesa %s y por la web se mueven hasta %d MiB de una vez. %s", rel, humanSize(g.Size), maxBytes>>20, how)
	}
	if !direct {
		for _, f := range g.Files {
			if f.Size > proposals.MaxFileBytes {
				return fmt.Sprintf("«%s» pesa más de 1 MiB y una propuesta no puede llevarlo. Pídeselo a alguien que pueda escribir en el tronco.", f.Path)
			}
		}
	}
	return ""
}

// ---------- el formulario y la página ----------

type gestionForm struct {
	Base                             uint64
	Stamp, Orig, Dest, Motive, Notes string
	Mass                             bool // confirma el borrado masivo que jig frenó
}

// fits dice si el formulario se puede volver a pintar: toda página de error repite lo escrito, y el cuerpo admite
// megas. Una huella que no mide lo que una huella se descarta.
func (f *gestionForm) fits() bool {
	if len(f.Stamp) != sha256.Size*2 {
		f.Stamp = ""
	}
	return len(f.Orig)+len(f.Dest)+len(f.Motive)+len(f.Notes) <= editFieldsMax
}

func readGestionForm(r *http.Request) gestionForm {
	v := r.PostFormValue
	base, _ := strconv.ParseUint(strings.TrimSpace(v("base")), 10, 64)
	return gestionForm{
		Base: base, Stamp: strings.TrimSpace(v("huella")), Orig: strings.TrimSpace(v("ruta_orig")), Dest: strings.TrimSpace(v("ruta")),
		Motive: strings.TrimSpace(v("motivo")), Notes: strings.TrimSpace(toLF(v("notas"))), Mass: v("masivo") == "1",
	}
}

// GestionConflict es lo que cambió entre lo que se enseñó (@Base) y la punta (@Tip).
type GestionConflict struct {
	Base, Tip               uint64
	Added, Changed, Removed []string
}

// GestionMass es el freno de borrado masivo de jig.
type GestionMass struct {
	Lost, Total int
}

func (m *GestionMass) Error() string { return "jig frenó un borrado masivo" }

// GestionVM es la página de renombrar, mover o eliminar.
type GestionVM struct {
	Page
	RefBase    string
	Move       bool
	Direct     bool
	Limits     UploadLimits // los mismos que los de una subida
	Dir        bool
	Tip        uint64
	Form       gestionForm
	Count      int
	Size       int64
	Paths      []string // los primeros archivos de una carpeta
	More       int
	Blocked    string // por qué la web no puede hacerlo
	Alert      string
	Zone       *ZoneNote
	ZoneUnsure string // no se pudo saber de alguna ruta: se trata como si hubiera zona
	Config     bool   // toca jig.toml
	// Lo que gestionRender pregunta por zonas (gestionFill): solo cuando hay página que pintar, no al guardar.
	zoneProject store.Project
	zonePaths   []string
	zoneUnread  bool // la carpeta es tan grande que no se recorrió
	Conflict    *GestionConflict
	Mass        *GestionMass
	Gone        bool // ya no está en el tronco
	CancelHref  string
}

func (vm GestionVM) Action() string {
	if vm.Move {
		return vm.RefBase + "/mover"
	}
	return vm.RefBase + "/eliminar"
}

func (vm GestionVM) Heading() string {
	name := path.Base(vm.Form.Orig)
	if vm.Dir {
		name = "la carpeta " + name
	}
	if vm.Move {
		return "Renombrar o mover " + name
	}
	return "Eliminar " + name
}

func (vm GestionVM) Intro() string {
	switch {
	case vm.Direct && vm.Move:
		return "Entra al tronco como un cambio nuevo a nombre de tu cuenta. El contenido no cambia, solo la ruta."
	case vm.Direct:
		return "Entra al tronco como un cambio nuevo. Lo eliminado sigue en la historia: puedes verlo en un @N anterior."
	}
	return "Aquí no entras directo al tronco: se crea una propuesta que un miembro del proyecto tiene que unir."
}

func (vm GestionVM) Button() string {
	switch {
	case !vm.Direct && vm.Move:
		return "Proponer el cambio"
	case !vm.Direct:
		return "Proponer eliminarlo"
	case vm.Move:
		return "Renombrar o mover"
	case vm.Dir:
		return "Eliminar la carpeta"
	}
	return "Eliminar el archivo"
}

func (vm GestionVM) MotiveLabel() string {
	if vm.Direct {
		return "Motivo del cambio"
	}
	return "Título de la propuesta"
}

// Affected es el titular de la lista: cuántos archivos toca.
func (vm GestionVM) Affected() string {
	return "Toca " + plural(vm.Count, "archivo", "archivos") + " (" + humanSize(vm.Size) + ")"
}

func (s *Server) gestionVM(ctx context.Context, ref ProjectRef, u *store.User, move bool, rel string) (GestionVM, error) {
	label := "Eliminar"
	if move {
		label = "Renombrar o mover"
	}
	ev, err := s.editPage(ctx, ref, u, rel, label)
	if err != nil {
		return GestionVM{}, err
	}
	limits, err := s.uploadLimits(ctx, ev.Direct)
	if err != nil {
		return GestionVM{}, err
	}
	return GestionVM{Page: ev.Page, RefBase: ref.Base(), Move: move, Direct: ev.Direct, Limits: limits, Tip: ev.Tip, CancelHref: ev.CancelHref}, nil
}

// gestionFill llena la página con lo que hay en g.
func (s *Server) gestionFill(ctx context.Context, ref ProjectRef, vm *GestionVM, g gestionSnap) {
	rel := vm.Form.Orig
	vm.Dir, vm.Count, vm.Size = g.Dir, g.Count, g.Size
	touched := []string{rel}
	dest, err := gestionDest(vm.Form.Dest, rel)
	moved := err == nil && dest != rel // un destino que no vale no se pregunta: tampoco se escribe
	if moved {
		touched = append(touched, dest)
	}
	if g.Dir {
		for _, f := range g.Files[:min(len(g.Files), gestionListMax)] {
			vm.Paths = append(vm.Paths, f.Path)
		}
		vm.More = g.Count - len(vm.Paths)
		for _, f := range g.Files { // todos, no solo los que se enseñan, y donde quedarían
			touched = append(touched, f.Path)
			if vm.Move && moved {
				touched = append(touched, movedTo(f.Path, rel, dest))
			}
		}
	}
	l := codeLinks{Base: ref.Base(), Tx: vm.Tip, AtTip: true}
	if g.Dir {
		vm.CancelHref = l.Tree(rel)
	}
	vm.Blocked = gestionTope(g, rel, vm.Move, vm.Direct, vm.Limits)
	vm.zoneProject, vm.zonePaths, vm.zoneUnread = ref.Project, touched, g.TooMany
	vm.Config = vm.Form.Dest == "jig.toml" || slices.ContainsFunc(g.Files, func(f gestionFile) bool { return f.Path == "jig.toml" })
}

func (s *Server) gestionRender(w http.ResponseWriter, r *http.Request, vm GestionVM, status int, msg string) {
	vm.Alert = msg
	s.gestionZones(r.Context(), &vm)
	s.render(w, r, status, gestionPage(vm))
}

// gestionZones pone en la página las zonas de todo lo que toca, o el aviso de que no se pudo saber.
func (s *Server) gestionZones(ctx context.Context, vm *GestionVM) {
	if vm.zonePaths == nil {
		return
	}
	zones := s.askZones(ctx, vm.zoneProject, vm.zonePaths, zoneAskTime)
	vm.Zone, vm.ZoneUnsure = zones.Union(), zones.Unsure("lo que toca")
	if vm.zoneUnread {
		if pol, err := s.zonePolicy(ctx, vm.zoneProject); err != nil || pol.Enabled && len(pol.Zones) > 0 {
			vm.ZoneUnsure = unsureZoneText("lo que toca", "la carpeta tiene demasiados archivos para mirarlos")
		}
	}
}

// ---------- abrir ----------

func (s *Server) registerGestion(p *http.ServeMux) {
	const b = "/{org}/{proj}"
	p.HandleFunc("GET "+b+"/mover/{path...}", s.project(s.openingProject(s.gestionShow(true))))
	p.HandleFunc("GET "+b+"/eliminar/{path...}", s.project(s.openingProject(s.gestionShow(false))))
	p.HandleFunc("GET "+b+"/nueva-carpeta/{path...}", s.project(s.openingProject(s.newFolder)))
	p.HandleFunc("POST "+b+"/mover", s.project(s.openingProject(s.editWriter(s.gestionPost(true)))))
	p.HandleFunc("POST "+b+"/eliminar", s.project(s.openingProject(s.editWriter(s.gestionPost(false)))))
}

func (s *Server) gestionShow(move bool) func(http.ResponseWriter, *http.Request, ProjectRef, *store.User) {
	return func(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
		if !s.editGate(w, r, ref, u) {
			return
		}
		ctx := r.Context()
		rel, err := checkEditPath(strings.TrimSuffix(r.PathValue("path"), "/"))
		if err != nil {
			s.fail(w, r, http.StatusNotFound, "Esa ruta no es válida", "La raíz del proyecto no se mueve ni se elimina; elige un archivo o una carpeta.")
			return
		}
		if _, view := s.edicion.limiters(); !view.allow(u.ID.String()) {
			s.fail(w, r, http.StatusTooManyRequests, "Demasiadas páginas seguidas", overRate(w, r, view, u.ID.String(), editViews))
			return
		}
		tip, err := s.editTip(ctx, ref.Project)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		g, err := s.gestionSnapshot(ctx, ref.Project.JigdProject, tip, rel)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		if !g.Exists {
			s.fail(w, r, http.StatusNotFound, "Eso no existe en la punta", "Puede que lo eliminaran o lo movieran. Mira su historia para saber dónde está ahora.")
			return
		}
		vm, err := s.gestionVM(ctx, ref, u, move, rel)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		vm.Form = gestionForm{Base: tip, Stamp: g.Stamp(), Orig: rel, Dest: rel}
		if !move {
			vm.Form.Dest = ""
		}
		s.gestionFill(ctx, ref, &vm, g)
		s.gestionRender(w, r, vm, http.StatusOK, "")
	}
}

// ---------- hacer ----------

func (s *Server) gestionPost(move bool) writeFn {
	return func(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
		ctx := r.Context()
		f := readGestionForm(r)
		if !f.fits() {
			s.fail(w, r, http.StatusRequestEntityTooLarge, "El cambio es demasiado grande", "La ruta, el motivo y las notas son demasiado largos. Vuelve atrás: tu texto sigue en el formulario.")
			return
		}
		rel, err := checkEditPath(f.Orig)
		if err != nil || rel != f.Orig {
			s.fail(w, r, http.StatusBadRequest, "Falta el archivo", "El formulario no dice qué mover o eliminar: ábrelo desde su página.")
			return
		}
		if !move {
			f.Dest = ""
		}
		vm, err := s.gestionVM(ctx, ref, &u, move, rel)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		vm.Form = f
		if save, _ := s.edicion.limiters(); !save.allow(u.ID.String()) {
			obs.CountRateLimited(obs.LimiterEdicion)
			s.gestionRender(w, r, vm, http.StatusTooManyRequests, overRate(w, r, save, u.ID.String(), editSaves)+" Lo que escribiste sigue aquí.")
			return
		}
		if f.Base == 0 || f.Base > vm.Tip || len(f.Stamp) != sha256.Size*2 {
			s.gestionRender(w, r, vm, http.StatusUnprocessableEntity, "Al formulario le falta la versión con la que abriste la página: vuelve a abrirla.")
			return
		}
		project := ref.Project.JigdProject
		base, err := s.gestionSnapshot(ctx, project, f.Base, rel)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		if !base.Exists || (!base.TooMany && base.Stamp() != f.Stamp) {
			s.gestionRender(w, r, vm, http.StatusUnprocessableEntity, fmt.Sprintf("El formulario no corresponde a @%d de %s. Vuelve a abrir la página.", f.Base, rel))
			return
		}
		// Con escritura directa se parte de la punta y tiene que seguir igual; una propuesta parte del @N que se enseñó.
		cur, at := base, f.Base
		if vm.Direct {
			at = vm.Tip
			if at != f.Base {
				if cur, err = s.gestionSnapshot(ctx, project, at, rel); err != nil {
					s.jigdFail(w, r, err)
					return
				}
			}
			if !cur.Exists || cur.Dir != base.Dir || cur.TooMany || cur.Stamp() != f.Stamp {
				s.gestionConflict(w, r, ref, vm, base, cur, at)
				return
			}
		}
		s.gestionFill(ctx, ref, &vm, cur)
		if vm.Blocked != "" {
			s.gestionRender(w, r, vm, http.StatusUnprocessableEntity, "")
			return
		}
		dest := ""
		if move {
			if dest, err = gestionDest(f.Dest, rel); err != nil {
				s.gestionRender(w, r, vm, http.StatusUnprocessableEntity, err.Error())
				return
			}
			if dest == rel {
				s.gestionRender(w, r, vm, http.StatusUnprocessableEntity, "La ruta nueva es la misma que la actual: cámbiala.")
				return
			}
			why, err := s.destinoLibre(ctx, project, at, rel, dest)
			if err != nil {
				s.jigdFail(w, r, err)
				return
			}
			if why != "" {
				s.gestionRender(w, r, vm, http.StatusConflict, why)
				return
			}
			for _, file := range cur.Files {
				if _, err := checkEditPath(movedTo(file.Path, rel, dest)); err != nil {
					s.gestionRender(w, r, vm, http.StatusUnprocessableEntity, fmt.Sprintf("«%s» no puede quedar en «%s»: %s", file.Path, movedTo(file.Path, rel, dest), err.Error()))
					return
				}
			}
		}
		if msg := checkEditMotive(editForm{Motive: f.Motive, Notes: f.Notes}, !vm.Direct); msg != "" {
			s.gestionRender(w, r, vm, http.StatusUnprocessableEntity, msg)
			return
		}
		var out editOutcome
		if vm.Direct {
			out, err = s.gestionLand(ctx, ref.Project, u, f, at, dest, cur)
		} else {
			out, err = s.gestionPropose(ctx, ref.Project, u, f, dest, cur)
		}
		if err != nil {
			var (
				mass *GestionMass
				ee   *editErr
				ue   *proposals.Error
				mem  *tope.MemoryError
			)
			switch {
			case errors.As(err, &mem): // sin sitio en la memoria: el formulario vuelve con lo escrito
				mem.SetHeader(w.Header())
				s.gestionRender(w, r, vm, mem.Status(), mem.UserMessage()+" Lo que escribiste sigue aquí.")
			case errors.As(err, &mass):
				vm.Mass = mass
				s.gestionRender(w, r, vm, http.StatusConflict, "")
			case errors.As(err, &ee):
				s.gestionRender(w, r, vm, ee.Status, ee.Msg)
			case errors.As(err, &ue):
				s.gestionRender(w, r, vm, limitStatus(w, r, ue, http.StatusUnprocessableEntity), ue.Msg)
			default:
				var je *jigd.Error
				if errors.As(err, &je) && je.Code == "Conflict" { // alguien entró algo entre la comprobación y el `land`
					if tip, terr := s.editTip(ctx, ref.Project); terr == nil {
						if now, serr := s.gestionSnapshot(ctx, project, tip, rel); serr == nil && (!now.Exists || now.Stamp() != f.Stamp) {
							vm.Tip, vm.Zone, vm.Paths, vm.zonePaths = tip, nil, nil, nil
							s.gestionConflict(w, r, ref, vm, base, now, tip)
							return
						}
					}
				}
				if msg, status := editJigMessage(err); msg != "" {
					s.gestionRender(w, r, vm, status, msg)
					return
				}
				s.logErr(r, err)
				s.jigdFail(w, r, err)
			}
			return
		}
		s.gestionDone(w, r, ref, u, rel, dest, cur, out)
	}
}

// gestionConflict no escribe nada: dice qué rutas aparecieron, cambiaron o desaparecieron y deja el formulario con el destino y el
// motivo escritos, ya sobre la punta, para confirmar otra vez.
func (s *Server) gestionConflict(w http.ResponseWriter, r *http.Request, ref ProjectRef, vm GestionVM, base, cur gestionSnap, tip uint64) {
	c := &GestionConflict{Base: vm.Form.Base, Tip: tip}
	if !cur.TooMany {
		before := map[string]gestionFile{}
		for _, f := range base.Files {
			before[f.Path] = f
		}
		for _, f := range cur.Files {
			old, had := before[f.Path]
			switch {
			case !had:
				c.Added = append(c.Added, f.Path)
			case old != f:
				c.Changed = append(c.Changed, f.Path)
			}
			delete(before, f.Path)
		}
		for p := range before {
			c.Removed = append(c.Removed, p)
		}
		slices.Sort(c.Removed)
	}
	vm.Conflict = c
	vm.Form.Base, vm.Form.Stamp = tip, cur.Stamp()
	if !cur.Exists || cur.Dir != base.Dir {
		vm.Gone, vm.Dir = true, base.Dir
		vm.CancelHref = codeLinks{Base: ref.Base(), Tx: tip, AtTip: true}.Tree("")
	} else {
		s.gestionFill(r.Context(), ref, &vm, cur)
	}
	s.gestionRender(w, r, vm, http.StatusConflict, "")
}

// gestionContents lee en @tx el contenido de cada archivo que se mueve.
func (s *Server) gestionContents(ctx context.Context, project string, tx uint64, files []gestionFile) ([][]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, gestionReadTime)
	defer cancel()
	out := make([][]byte, len(files))
	err := parallel(len(files), func(i int) (err error) {
		out[i], _, err = s.jd.ReadFile(ctx, project, tx, files[i].Path, gestionMoveMax)
		return err
	})
	return out, err
}

func gestionVerb(rel, dest string) string {
	if parentDir(rel) == parentDir(dest) {
		return "Renombrar"
	}
	return "Mover"
}

// gestionWhat es la frase de la operación: la tarea que queda en jig.
func gestionWhat(rel, dest string, dir bool) string {
	name := rel
	if dir {
		name = "la carpeta " + rel
	}
	if dest == "" {
		return "Eliminar " + name
	}
	return gestionVerb(rel, dest) + " " + name + " a " + dest
}

// gestionLand hace el cambio en el tronco: un solo `land` con las rutas viejas borradas y, al mover, las nuevas escritas con el
// contenido y el bit de ejecución que tenían en @at.
func (s *Server) gestionLand(ctx context.Context, p store.Project, u store.User, f gestionForm, at uint64, dest string, g gestionSnap) (editOutcome, error) {
	if dest != "" { // al mover se carga todo el contenido; al borrar, nada
		held, release, err := tope.Heavy.Reserve(ctx, moveMemory(g))
		if err != nil {
			return editOutcome{}, err
		}
		defer release()
		ctx = held
	}
	ctx = jigd.WithIdentity(ctx, jigd.Identity{Handle: u.Handle})
	files := make([]jigd.LandFile, 0, 2*len(g.Files))
	for _, file := range g.Files {
		files = append(files, jigd.LandFile{Path: file.Path, Delete: true})
	}
	if dest != "" {
		content, err := s.gestionContents(ctx, p.JigdProject, at, g.Files)
		if err != nil {
			return editOutcome{}, err
		}
		for i, file := range g.Files {
			files = append(files, jigd.LandFile{Path: movedTo(file.Path, f.Orig, dest), Content: content[i], Exec: file.Exec})
		}
	}
	agent, human := s.webIdentity(ctx, u)
	ctx, cancel := jigd.Uncut(ctx) // desde aquí jig puede entrar el cambio aunque se cierre la pestaña
	defer cancel()
	landed, err := s.jd.Land(ctx, jigd.LandInput{Project: p.JigdProject, Base: at, IfUnchangedSince: at, Files: files, AllowMassDelete: f.Mass,
		Task: gestionWhat(f.Orig, dest, g.Dir) + " desde la web", Agent: agent, Human: human, Motive: f.Motive, Notes: editNotes(editForm{Notes: f.Notes})})
	if err != nil {
		var je *jigd.Error
		var d struct {
			Reason    string `json:"reason"`
			Lost      int    `json:"lost"`
			BaseFiles int    `json:"base_files"`
		}
		if errors.As(err, &je) && json.Unmarshal(je.Details, &d) == nil {
			switch d.Reason {
			case "mass_delete":
				return editOutcome{}, &GestionMass{Lost: d.Lost, Total: d.BaseFiles}
			case "too_large": // un jig sin `blob_put` no recibe un binario que en base64 pasa de la petición
				return editOutcome{}, editFail(http.StatusUnprocessableEntity, "Pesa demasiado para moverlo de una vez por la web. No se guardó nada: hazlo por partes o con jig.")
			}
		}
		return editOutcome{}, err
	}
	switch {
	case landed.NothingToLand:
		return editOutcome{}, editFail(http.StatusUnprocessableEntity, "jig dice que no hay nada que entrar: el tronco ya está así.")
	case landed.IsPending():
		return editOutcome{Pending: true, Approval: landed.Approval}, nil
	}
	s.registrarAutoria(ctx, p.ID, landed.Tx, u.ID, u.ID)
	return editOutcome{Tx: landed.Tx, SinCheck: landed.CheckSkipped}, nil
}

// gestionPropose crea la propuesta con las mismas rutas, sobre el @N que se enseñó.
func (s *Server) gestionPropose(ctx context.Context, p store.Project, u store.User, f gestionForm, dest string, g gestionSnap) (editOutcome, error) {
	if dest != "" { // al mover se carga todo el contenido; al borrar, nada
		held, release, err := tope.Heavy.Reserve(ctx, moveMemory(g))
		if err != nil {
			return editOutcome{}, err
		}
		defer release()
		ctx = held
	}
	var content [][]byte
	if dest != "" {
		var err error
		if content, err = s.gestionContents(ctx, p.JigdProject, f.Base, g.Files); err != nil {
			return editOutcome{}, err
		}
	}
	var files []proposals.FileInput
	for i, file := range g.Files {
		files = append(files, proposals.FileInput{Path: file.Path, Delete: true})
		if dest != "" {
			files = append(files, proposals.FileInput{Path: movedTo(file.Path, f.Orig, dest), Content: content[i], Executable: file.Exec})
		}
	}
	pr, err := s.props.Create(ctx, p, u, proposals.Input{Title: f.Motive, Body: f.Notes, BaseTx: f.Base, Files: files})
	if err != nil {
		return editOutcome{}, err
	}
	return editOutcome{Proposal: pr.Number}, nil
}

func (s *Server) gestionDone(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, rel, dest string, g gestionSnap, out editOutcome) {
	c := webChange{Action: "code.delete", What: gestionWhat(rel, dest, g.Dir), Flash: "edit-borrado", Back: parentDir(rel),
		Detail: map[string]any{"path": rel, "files": g.Count}}
	if dest != "" {
		c.Action, c.Flash, c.Back = "code.rename", "edit-entro", parentDir(dest)
		c.Detail = map[string]any{"path": dest, "from": rel, "files": g.Count}
	}
	if g.Dir {
		c.Action += "_dir"
	}
	s.webChangeDone(w, r, ref, u, out, c)
}

// ---------- nueva carpeta ----------

// NewFolderVM es la página de «Nueva carpeta». No escribe nada: jig no guarda carpetas vacías, así que pide la carpeta y su primer
// archivo y abre el editor.
type NewFolderVM struct {
	Page
	Dir        string // la carpeta donde se crea ("" es la raíz)
	Folder     string
	File       string
	Alert      string
	Action     string
	CancelHref string
}

func (s *Server) newFolder(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.editGate(w, r, ref, u) {
		return
	}
	ctx := r.Context()
	dir := strings.Trim(r.PathValue("path"), "/")
	if dir != "" {
		clean, err := checkEditPath(dir)
		if err != nil {
			s.fail(w, r, http.StatusNotFound, "Esa carpeta no es válida", "La ruta no puede salirse del proyecto.")
			return
		}
		dir = clean
	}
	ev, err := s.editPage(ctx, ref, u, "", "Nueva carpeta")
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	l := codeLinks{Base: ref.Base(), Tx: ev.Tip, AtTip: true}
	q := r.URL.Query()
	vm := NewFolderVM{Page: ev.Page, Dir: dir, Folder: strings.Trim(strings.TrimSpace(q.Get("carpeta")), "/"), File: strings.TrimSpace(q.Get("archivo")),
		Action: ref.Base() + "/nueva-carpeta/" + escPath(dir), CancelHref: l.Tree(dir)}
	if dir != "" {
		vm.Crumbs = append([]Crumb{{Label: ref.Project.Name, Href: ref.Base()}}, append(s.pathCrumbs(l, dir, true), Crumb{Label: "Nueva carpeta"})...)
	}
	if !q.Has("carpeta") {
		vm.File = "README.md"
		s.render(w, r, http.StatusOK, newFolderPage(vm))
		return
	}
	fail := func(status int, msg string) {
		vm.Alert = msg
		s.render(w, r, status, newFolderPage(vm))
	}
	switch {
	case vm.Folder == "":
		fail(http.StatusUnprocessableEntity, "Escribe el nombre de la carpeta.")
		return
	case vm.File == "" || strings.Contains(vm.File, "/"):
		fail(http.StatusUnprocessableEntity, "Escribe el nombre del primer archivo, sin «/»: por ejemplo README.md.")
		return
	}
	full, err := checkEditPath(path.Join(dir, vm.Folder) + "/" + vm.File)
	// path.Join resolvería «..»: se mira también lo escrito, tal cual.
	if _, raw := checkEditPath(vm.Folder + "/" + vm.File); raw != nil {
		err = raw
	}
	if err != nil {
		fail(http.StatusUnprocessableEntity, err.Error())
		return
	}
	why, err := s.destinoLibre(ctx, ref.Project.JigdProject, ev.Tip, "", parentDir(full))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if why != "" {
		fail(http.StatusConflict, why)
		return
	}
	// El editor se abre desde la carpeta que ya existe, así «Cancelar» tiene a dónde volver.
	http.Redirect(w, r, ref.Base()+"/crear/"+escPath(dir)+"?archivo="+url.QueryEscape(vm.Folder+"/"+vm.File), http.StatusSeeOther)
}
