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

	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/obs"
	"jighub/internal/proposals"
	"jighub/internal/reglaclaves"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Renombrar, mover, duplicar y eliminar archivos y carpetas, el permiso de ejecución de un archivo, y «Nueva carpeta» (docs/CODIGO.md, «Gestión de archivos y carpetas»). No hay otro
// camino de escritura: con `project.land` es un solo `land {base, files}`, con `project.propose` una propuesta, igual que el editor
// (code_edicion.go). El contenido no pasa por ningún cuadro de texto, así que vale para binarios, archivos grandes y no UTF-8.
//
// El formulario guarda el @N con que se abrió y la huella de la lista de archivos que se enseñó (ruta, hash, ejecutable y tamaño). Antes
// de escribir se vuelve a listar en la punta: si algo apareció, cambió o desapareció, no se toca nada y se dice qué rutas.

// gestionSnap es un archivo o una carpeta tal como está en un @N.
type gestionSnap struct {
	Exists  bool
	Dir     bool
	Count   int // archivos (en una carpeta, todos los de dentro)
	Size    int64
	Files   []vcodigo.GestionFile // ordenados por ruta; vacío si TooMany
	Link    string                // el primer enlace simbólico que hay
	TooMany bool                  // pasa de webLandMaxEntries: no se recorrió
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

func (g *gestionSnap) Add(e jigd.TreeEntry) {
	f := vcodigo.GestionFile{Path: e.Path, Size: e.Size, Exec: vcodigo.ModeExec(e.Mode)}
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
	ctx, cancel := context.WithTimeout(ctx, vcodigo.GestionReadTime)
	defer cancel()
	parent, err := s.jd.Tree(ctx, project, tx, vcodigo.ParentDir(rel))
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
		g.Add(e)
		g.Count = 1
		return g, nil
	}
	if e.Files > vcodigo.WebLandMaxEntries {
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
				g.Add(c)
			}
		}
		if len(g.Files) > vcodigo.WebLandMaxEntries {
			g.TooMany, g.Count, g.Size, g.Files = true, max(e.Files, len(g.Files)), max(e.Size, g.Size), nil
			return g, nil
		}
		level = next
	}
	slices.SortFunc(g.Files, func(a, b vcodigo.GestionFile) int { return strings.Compare(a.Path, b.Path) })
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
	sem := make(chan struct{}, vcodigo.GestionReads)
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
	return vcodigo.CheckEditPath(raw)
}

// gestionTope dice por qué la web no puede hacer esto de una vez; vacío si puede. Se enseña antes del formulario.
func gestionTope(g gestionSnap, rel string, move, copyIt, direct bool, l vcodigo.UploadLimits) string {
	maxEntries, per, verb := l.Files, 1, "eliminan"
	maxBytes := min(l.Bytes, vcodigo.GestionMoveMax)
	switch {
	case copyIt:
		verb = "duplican"
	case move:
		per, verb = 2, "mueven"
	}
	switch {
	case g.Count*per > maxEntries:
		return fmt.Sprintf("«%s» tiene %d archivos y por la web se %s hasta %d de una vez. Hazlo por partes (una subcarpeta cada vez) o con jig.", rel, g.Count, verb, maxEntries/per)
	case g.Link != "":
		return fmt.Sprintf("«%s» es un enlace simbólico y la web no los mueve, duplica ni elimina. Hazlo con jig.", g.Link)
	case move && g.Size > maxBytes:
		how := "Hazlo con jig."
		if g.Dir {
			how = "Hazlo por partes o con jig."
		}
		return fmt.Sprintf("«%s» pesa %s y por la web se %s hasta %d MiB de una vez. %s", rel, vbase.HumanSize(g.Size), verb, maxBytes>>20, how)
	}
	if !direct {
		for _, f := range g.Files {
			if most := int64(proposals.CurrentLimits().FileBytes); f.Size > most {
				return fmt.Sprintf("«%s» pesa más de %d MiB y una propuesta no puede llevarlo. Pídeselo a alguien que pueda escribir en el tronco.", f.Path, most>>20)
			}
		}
	}
	return ""
}

// chmodTope dice por qué la web no puede cambiar el permiso de rel; vacío si puede. jig pide el contenido entero para cambiarlo.
func chmodTope(g gestionSnap, rel string, direct bool, l vcodigo.UploadLimits) string {
	if g.Dir {
		return fmt.Sprintf("«%s» es una carpeta: el permiso de ejecución es de un archivo.", rel)
	}
	return gestionTope(g, rel, true, true, direct, l)
}

// ---------- el formulario y la página ----------

func readGestionForm(r *http.Request) vcodigo.GestionForm {
	v := r.PostFormValue
	base, _ := strconv.ParseUint(strings.TrimSpace(v("base")), 10, 64)
	return vcodigo.GestionForm{
		Base: base, Stamp: strings.TrimSpace(v("huella")), Orig: strings.TrimSpace(v("ruta_orig")), Dest: strings.TrimSpace(v("ruta")),
		Motive: strings.TrimSpace(v("motivo")), Notes: strings.TrimSpace(vbase.ToLF(v("notas"))), Mass: v("masivo") == "1",
	}
}

// gestionPasos son los primeros gestionListMax archivos de g con la ruta en que quedarían, y cuántos más hay.
func gestionPasos(g gestionSnap, rel, dest string) (out []vcodigo.GestionPaso, more int) {
	for _, f := range g.Files[:min(len(g.Files), vcodigo.GestionListMax)] {
		out = append(out, vcodigo.GestionPaso{From: f.Path, To: vcodigo.MovedTo(f.Path, rel, dest)})
	}
	return out, g.Count - len(out)
}

// gestionKind es lo que hace cada página: su tramo de la ruta y cómo se llama en las migas.
var gestionKind = map[string]struct {
	Label               string `json:"-"`
	move, copyIt, chmod bool
}{
	"duplicar": {Label: "Duplicar", move: true, copyIt: true},
	"eliminar": {Label: "Eliminar"},
	"mover":    {Label: "Renombrar o mover", move: true},
	"permiso":  {Label: "Permiso de ejecución", chmod: true},
}

func (s *Server) gestionVM(ctx context.Context, ref vbase.ProjectRef, u *store.User, kind, rel string) (vcodigo.GestionVM, error) {
	k := gestionKind[kind]
	label := k.Label
	ev, err := s.editPage(ctx, ref, u, rel, label)
	if err != nil {
		return vcodigo.GestionVM{}, err
	}
	limits, err := s.uploadLimits(ctx, ev.Direct)
	if err != nil {
		return vcodigo.GestionVM{}, err
	}
	return vcodigo.GestionVM{Page: ev.Page, RefBase: ref.Base(), Move: k.move, Copy: k.copyIt, Chmod: k.chmod, Direct: ev.Direct, Limits: limits, Tip: ev.Tip, CancelHref: ev.CancelHref}, nil
}

// gestionFill llena la página con lo que hay en g.
func (s *Server) gestionFill(ctx context.Context, ref vbase.ProjectRef, vm *vcodigo.GestionVM, g gestionSnap) {
	rel := vm.Form.Orig
	vm.Dir, vm.Count, vm.Size = g.Dir, g.Count, g.Size
	var touched []string
	if !vm.Copy { // al duplicar, el original no se toca
		touched = append(touched, rel)
	}
	dest, err := gestionDest(vm.Form.Dest, rel)
	moved := err == nil && dest != rel // un destino que no vale no se pregunta: tampoco se escribe
	if moved {
		touched = append(touched, dest)
	}
	if g.Dir {
		for _, f := range g.Files[:min(len(g.Files), vcodigo.GestionListMax)] {
			vm.Paths = append(vm.Paths, f.Path)
		}
		vm.More = g.Count - len(vm.Paths)
		for _, f := range g.Files { // todos, no solo los que se enseñan, y donde quedarían
			if !vm.Copy {
				touched = append(touched, f.Path)
			}
			if vm.Move && moved {
				touched = append(touched, vcodigo.MovedTo(f.Path, rel, dest))
			}
		}
	}
	l := vbase.CodeLinks{Base: ref.Base(), Tx: vm.Tip, AtTip: true}
	if g.Dir {
		vm.CancelHref = l.Tree(rel)
	}
	vm.Blocked = gestionTope(g, rel, vm.Move, vm.Copy, vm.Direct, vm.Limits)
	if vm.Chmod {
		vm.Exec = len(g.Files) == 1 && g.Files[0].Exec
		vm.Blocked = chmodTope(g, rel, vm.Direct, vm.Limits)
	}
	vm.ZoneProject, vm.ZonePaths, vm.ZoneUnread = ref.Project, touched, g.TooMany
	vm.Config = vm.Form.Dest == "jig.toml" || !vm.Copy && slices.ContainsFunc(g.Files, func(f vcodigo.GestionFile) bool { return f.Path == "jig.toml" })
}

func (s *Server) gestionRender(w http.ResponseWriter, r *http.Request, vm vcodigo.GestionVM, status int, msg string) {
	vm.Alert = msg
	s.gestionZones(r.Context(), &vm)
	s.render(w, r, status, vcodigo.GestionPage(vm))
}

// gestionZones pone en la página las zonas de todo lo que toca, o el aviso de que no se pudo saber.
func (s *Server) gestionZones(ctx context.Context, vm *vcodigo.GestionVM) {
	if vm.ZonePaths == nil {
		return
	}
	zones := s.askZones(ctx, vm.ZoneProject, vm.ZonePaths, zoneAskTime)
	vm.Zone, vm.ZoneUnsure = zones.Union(), zones.Unsure("lo que toca")
	if vm.ZoneUnread {
		if pol, err := s.zonePolicy(ctx, vm.ZoneProject); err != nil || pol.Enabled && len(pol.Zones) > 0 {
			vm.ZoneUnsure = unsureZoneText("lo que toca", "la carpeta tiene demasiados archivos para mirarlos")
		}
	}
}

// ---------- abrir ----------

func (s *Server) registerGestion(p *http.ServeMux) {
	const b = "/{org}/{proj}"
	for kind := range gestionKind {
		p.HandleFunc("GET "+b+"/"+kind+"/{path...}", s.project(s.openingProject(s.gestionShow(kind))))
		p.HandleFunc("POST "+b+"/"+kind, s.project(s.openingProject(s.editWriter(s.gestionPost(kind)))))
	}
	p.HandleFunc("GET "+b+"/nueva-carpeta/{path...}", s.project(s.openingProject(s.newFolder)))
}

// copyName es la ruta que se ofrece para la copia: «guia.md» queda «guia-copia.md».
func copyName(rel string, dir bool) string {
	ext := path.Ext(rel)
	if dir || ext == path.Base(rel) { // una carpeta, o un nombre que empieza por punto: no hay extensión que respetar
		ext = ""
	}
	return strings.TrimSuffix(rel, ext) + "-copia" + ext
}

func (s *Server) gestionShow(kind string) func(http.ResponseWriter, *http.Request, vbase.ProjectRef, *store.User) {
	k := gestionKind[kind]
	return func(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
		if !s.editGate(w, r, ref, u) {
			return
		}
		ctx := r.Context()
		rel, err := vcodigo.CheckEditPath(strings.TrimSuffix(r.PathValue("path"), "/"))
		if err != nil {
			s.fail(w, r, http.StatusNotFound, "Esa ruta no es válida", "La raíz del proyecto no se mueve, duplica ni elimina; elige un archivo o una carpeta.") // tampoco tiene permiso
			return
		}
		if _, view := s.edicion.limiters(); !view.allow(u.ID.String()) {
			s.fail(w, r, http.StatusTooManyRequests, "Demasiadas páginas seguidas", overRate(w, r, view, u.ID.String(), vcodigo.EditViews))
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
		vm, err := s.gestionVM(ctx, ref, u, kind, rel)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		vm.Form = vcodigo.GestionForm{Base: tip, Stamp: g.Stamp(), Orig: rel, Dest: rel, Copy: k.copyIt, Chmod: k.chmod}
		switch {
		case k.copyIt:
			vm.Form.Dest = copyName(rel, g.Dir)
		case !k.move:
			vm.Form.Dest = ""
		}
		s.gestionFill(ctx, ref, &vm, g)
		s.gestionRender(w, r, vm, http.StatusOK, "")
	}
}

// ---------- hacer ----------

func (s *Server) gestionPost(kind string) writeFn {
	k := gestionKind[kind]
	move, copyIt := k.move, k.copyIt
	return func(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
		ctx := r.Context()
		f := readGestionForm(r)
		f.Copy, f.Chmod = copyIt, k.chmod
		if !f.Fits() {
			s.fail(w, r, http.StatusRequestEntityTooLarge, "El cambio es demasiado grande", "La ruta, el motivo y las notas son demasiado largos. Vuelve atrás: tu texto sigue en el formulario.")
			return
		}
		rel, err := vcodigo.CheckEditPath(f.Orig)
		if err != nil || rel != f.Orig {
			s.fail(w, r, http.StatusBadRequest, "Falta el archivo", "El formulario no dice sobre qué archivo o carpeta es: ábrelo desde su página.")
			return
		}
		if !move {
			f.Dest = ""
		}
		vm, err := s.gestionVM(ctx, ref, &u, kind, rel)
		if err != nil {
			s.jigdFail(w, r, err)
			return
		}
		vm.Form = f
		look := move && r.PostFormValue("accion") == "ver" // solo mirar qué cambiaría: cuenta como una página
		lim, view := s.edicion.limiters()
		what := vcodigo.EditSaves
		if look {
			lim, what = view, vcodigo.EditViews
		}
		if !lim.allow(u.ID.String()) {
			obs.CountRateLimited(obs.LimiterEdicion)
			s.gestionRender(w, r, vm, http.StatusTooManyRequests, overRate(w, r, lim, u.ID.String(), what)+" Lo que escribiste sigue aquí.")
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
		// Con escritura directa se parte de la punta y tiene que seguir igual; una propuesta parte del @N que se enseñó. Quien
		// puede entrar al tronco puede elegir proponer (accion=proponer), y entonces valen los topes de una propuesta.
		direct := vm.Direct && r.PostFormValue("accion") != "proponer"
		cur, at := base, f.Base
		if direct {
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
		if vm.Direct && !direct {
			limits, err := s.uploadLimits(ctx, false)
			if err != nil {
				s.jigdFail(w, r, err)
				return
			}
			why := gestionTope(cur, rel, move, copyIt, false, limits)
			if k.chmod {
				why = chmodTope(cur, rel, false, limits)
			}
			if why != "" {
				s.gestionRender(w, r, vm, http.StatusUnprocessableEntity, why)
				return
			}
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
			gone := rel // lo que deja de existir: al duplicar, nada
			if copyIt {
				gone = ""
			}
			why, err := s.destinoLibre(ctx, project, at, gone, dest)
			if err != nil {
				s.jigdFail(w, r, err)
				return
			}
			if why != "" {
				s.gestionRender(w, r, vm, http.StatusConflict, why)
				return
			}
			rule := reglaclaves.For(ctx, s.jd, project)
			for _, file := range cur.Files {
				to := vcodigo.MovedTo(file.Path, rel, dest)
				_, err := vcodigo.CheckEditPath(to)
				if err == nil && rule.Blocks(to) { // claves y contraseñas
					err = errors.New(rule.Why(to))
				}
				if err != nil {
					s.gestionRender(w, r, vm, http.StatusUnprocessableEntity, fmt.Sprintf("«%s» no puede quedar en «%s»: %s", file.Path, to, err.Error()))
					return
				}
			}
			if copyIt { // una copia ocupa sitio: se mira como una subida
				if err := s.uploadRoom(ctx, ref, u, direct, cur.Size); err != nil {
					status, msg := s.uploadSpaceMessage(ctx, r, ref, u, direct, cur.Size, err)
					s.gestionRender(w, r, vm, status, msg)
					return
				}
			}
		}
		if look {
			vm.Preview, vm.PreviewMore = gestionPasos(cur, rel, dest)
			s.gestionRender(w, r, vm, http.StatusOK, "")
			return
		}
		if msg := checkEditMotive(editForm{Motive: f.Motive, Notes: f.Notes}, !vm.Direct); msg != "" {
			s.gestionRender(w, r, vm, http.StatusUnprocessableEntity, msg)
			return
		}
		f.Exec = k.chmod && !cur.Files[0].Exec
		var out editOutcome
		if direct {
			out, err = s.gestionLand(ctx, ref.Project, u, f, at, dest, cur)
		} else {
			out, err = s.gestionPropose(ctx, ref.Project, u, f, dest, cur)
		}
		if err != nil {
			var (
				mass *vcodigo.GestionMass
				ee   *vcodigo.EditErr
				ue   *proposals.Error
				mem  *tope.MemoryError
			)
			switch {
			case conv.IsHeld(err): // primera contribución (primeras.go)
				s.gestionRender(w, r, vm, http.StatusConflict, heldMessage(err))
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
							vm.Tip, vm.Zone, vm.Paths, vm.ZonePaths = tip, nil, nil, nil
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
		s.gestionDone(w, r, ref, u, f, dest, cur, out)
	}
}

// gestionConflict no escribe nada: dice qué rutas aparecieron, cambiaron o desaparecieron y deja el formulario con el destino y el
// motivo escritos, ya sobre la punta, para confirmar otra vez.
func (s *Server) gestionConflict(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, vm vcodigo.GestionVM, base, cur gestionSnap, tip uint64) {
	c := &vcodigo.GestionConflict{Base: vm.Form.Base, Tip: tip}
	if !cur.TooMany {
		before := map[string]vcodigo.GestionFile{}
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
		vm.CancelHref = vbase.CodeLinks{Base: ref.Base(), Tx: tip, AtTip: true}.Tree("")
	} else {
		s.gestionFill(r.Context(), ref, &vm, cur)
	}
	s.gestionRender(w, r, vm, http.StatusConflict, "")
}

// gestionContents lee en @tx el contenido de cada archivo que se mueve.
func (s *Server) gestionContents(ctx context.Context, project string, tx uint64, files []vcodigo.GestionFile) ([][]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, vcodigo.GestionReadTime)
	defer cancel()
	out := make([][]byte, len(files))
	err := parallel(len(files), func(i int) (err error) {
		out[i], _, err = s.jd.ReadFile(ctx, project, tx, files[i].Path, vcodigo.GestionMoveMax)
		return err
	})
	return out, err
}

// gestionLand hace el cambio en el tronco: un solo `land` con las rutas viejas borradas (salvo al duplicar) y, si hay ruta
// nueva, las nuevas escritas con el contenido y el bit de ejecución que tenían en @at.
func (s *Server) gestionLand(ctx context.Context, p store.Project, u store.User, f vcodigo.GestionForm, at uint64, dest string, g gestionSnap) (editOutcome, error) {
	writes := dest != "" || f.Chmod
	if writes { // al mover se carga todo el contenido; al borrar, nada
		held, release, err := tope.Heavy.Reserve(ctx, moveMemory(g))
		if err != nil {
			return editOutcome{}, err
		}
		defer release()
		ctx = held
	}
	ctx = jigd.WithIdentity(ctx, jigd.Identity{Handle: u.Handle})
	files := make([]jigd.LandFile, 0, 2*len(g.Files))
	if !f.Copy && !f.Chmod {
		for _, file := range g.Files {
			files = append(files, jigd.LandFile{Path: file.Path, Delete: true})
		}
	}
	if writes {
		content, err := s.gestionContents(ctx, p.JigdProject, at, g.Files)
		if err != nil {
			return editOutcome{}, err
		}
		for i, file := range g.Files {
			to, exec := f.Written(file, dest)
			files = append(files, jigd.LandFile{Path: to, Content: content[i], Exec: exec})
		}
	}
	agent, human := s.webIdentity(ctx, u)
	ctx, cancel := jigd.Uncut(ctx) // desde aquí jig puede entrar el cambio aunque se cierre la pestaña
	defer cancel()
	landed, err := s.jd.Land(ctx, jigd.LandInput{Project: p.JigdProject, Base: at, IfUnchangedSince: at, Files: files, AllowMassDelete: f.Mass,
		Task: f.What(dest, g.Dir) + " desde la web", Agent: agent, Human: human, Motive: f.Motive, Notes: editNotes(editForm{Notes: f.Notes})})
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
				return editOutcome{}, &vcodigo.GestionMass{Lost: d.Lost, Total: d.BaseFiles}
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
func (s *Server) gestionPropose(ctx context.Context, p store.Project, u store.User, f vcodigo.GestionForm, dest string, g gestionSnap) (editOutcome, error) {
	writes := dest != "" || f.Chmod
	if writes { // al mover se carga todo el contenido; al borrar, nada
		held, release, err := tope.Heavy.Reserve(ctx, moveMemory(g))
		if err != nil {
			return editOutcome{}, err
		}
		defer release()
		ctx = held
	}
	var content [][]byte
	if writes {
		var err error
		if content, err = s.gestionContents(ctx, p.JigdProject, f.Base, g.Files); err != nil {
			return editOutcome{}, err
		}
	}
	var files []proposals.FileInput
	for i, file := range g.Files {
		if !f.Copy && !f.Chmod {
			files = append(files, proposals.FileInput{Path: file.Path, Delete: true})
		}
		if writes {
			to, exec := f.Written(file, dest)
			files = append(files, proposals.FileInput{Path: to, Content: content[i], Executable: exec, SetMode: f.Chmod})
		}
	}
	pr, err := s.props.Create(ctx, p, u, proposals.Input{Title: f.Motive, Body: f.Notes, BaseTx: f.Base, Files: files})
	if err != nil {
		return editOutcome{}, err
	}
	return editOutcome{Proposal: pr.Number, Already: pr.AlreadyOpen}, nil
}

func (s *Server) gestionDone(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User, f vcodigo.GestionForm, dest string, g gestionSnap, out editOutcome) {
	rel := f.Orig
	c := webChange{Action: "code.delete", What: f.What(dest, g.Dir), Flash: "edit-borrado", Back: vcodigo.ParentDir(rel),
		Detail: map[string]any{"path": rel, "files": g.Count}}
	if dest != "" {
		c.Action, c.Flash, c.Back = "code.rename", "edit-entro", vcodigo.ParentDir(dest)
		c.Detail = map[string]any{"path": dest, "from": rel, "files": g.Count}
	}
	switch {
	case f.Copy:
		c.Action = "code.copy"
	case f.Chmod:
		c.Action, c.Flash, c.Back = "code.mode", "edit-entro", vcodigo.ParentDir(rel)
		c.Detail = map[string]any{"path": rel, "executable": f.Exec}
	}
	if g.Dir {
		c.Action += "_dir"
	}
	s.webChangeDone(w, r, ref, u, out, c)
}

// ---------- nueva carpeta ----------

func (s *Server) newFolder(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.editGate(w, r, ref, u) {
		return
	}
	ctx := r.Context()
	dir := strings.Trim(r.PathValue("path"), "/")
	if dir != "" {
		clean, err := vcodigo.CheckEditPath(dir)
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
	l := vbase.CodeLinks{Base: ref.Base(), Tx: ev.Tip, AtTip: true}
	q := r.URL.Query()
	vm := vcodigo.NewFolderVM{Page: ev.Page, Dir: dir, Folder: strings.Trim(strings.TrimSpace(q.Get("carpeta")), "/"), File: strings.TrimSpace(q.Get("archivo")),
		Action: ref.Base() + "/nueva-carpeta/" + vbase.EscPath(dir), CancelHref: l.Tree(dir)}
	if dir != "" {
		vm.Crumbs = append([]vbase.Crumb{{Label: ref.Project.Name, Href: ref.Base()}}, append(s.pathCrumbs(l, dir, true), vbase.Crumb{Label: "Nueva carpeta"})...)
	}
	if !q.Has("carpeta") {
		vm.File = "README.md"
		s.render(w, r, http.StatusOK, vcodigo.NewFolderPage(vm))
		return
	}
	fail := func(status int, msg string) {
		vm.Alert = msg
		s.render(w, r, status, vcodigo.NewFolderPage(vm))
	}
	switch {
	case vm.Folder == "":
		fail(http.StatusUnprocessableEntity, "Escribe el nombre de la carpeta.")
		return
	case vm.File == "" || strings.Contains(vm.File, "/"):
		fail(http.StatusUnprocessableEntity, "Escribe el nombre del primer archivo, sin «/»: por ejemplo README.md.")
		return
	}
	full, err := vcodigo.CheckEditPath(path.Join(dir, vm.Folder) + "/" + vm.File)
	// path.Join resolvería «..»: se mira también lo escrito, tal cual.
	if _, raw := vcodigo.CheckEditPath(vm.Folder + "/" + vm.File); raw != nil {
		err = raw
	}
	if err != nil {
		fail(http.StatusUnprocessableEntity, err.Error())
		return
	}
	why, err := s.destinoLibre(ctx, ref.Project.JigdProject, ev.Tip, "", vcodigo.ParentDir(full))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if why != "" {
		fail(http.StatusConflict, why)
		return
	}
	// El editor se abre desde la carpeta que ya existe, así «Cancelar» tiene a dónde volver.
	http.Redirect(w, r, ref.Base()+"/crear/"+vbase.EscPath(dir)+"?archivo="+url.QueryEscape(vm.Folder+"/"+vm.File), http.StatusSeeOther)
}
