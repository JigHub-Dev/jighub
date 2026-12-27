// Package comparar compara el código de dos proyectos, o de un derivado con su original, cada uno en la punta o en un @N de
// uno de sus troncos (docs/diseno/COMPARAR-PROYECTOS.md). jig no compara entre proyectos: se recorren los dos árboles carpeta a carpeta con las
// huellas que da `tree`, y solo se lee el contenido del archivo cuyo diff se pide.
//
// Permisos: Open decide con `may` sobre cada proyecto antes de pedir nada a jig; quien no puede leer uno recibe lo mismo que si
// no existiera. Lo comparten la web, la API y, sobre ella, el MCP y `jh`.
package comparar

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// Topes de una comparación. Lo que se recorta se dice en Result.Truncated.
const (
	// MaxFiles son las diferencias que se listan.
	MaxFiles = 2000
	// MaxDirs son las carpetas que se piden a jig, sumando los dos lados.
	MaxDirs = 4000
	// MaxDirEntries son las entradas que se miran de una carpeta (el máximo de un tramo de `tree`).
	MaxDirEntries = 10_000
	// MaxEntries son las entradas vistas en total.
	MaxEntries = 300_000
	// MaxTime es lo que dura como mucho el recorrido.
	MaxTime = 20 * time.Second
	// waitKeep es la memoria apartada que se conserva mientras jig contesta: lo ya listado.
	waitKeep = 4 << 20
)

var (
	// ErrNoProject no distingue un proyecto que no existe de uno que no se puede leer.
	ErrNoProject = negativa(textos.RevisionCompararCompararNoProyecto.T)
	// ErrNoWith: no se dijo contra qué comparar y no hay un original a la vista.
	ErrNoWith = negativa(textos.RevisionCompararCompararDiConCual.T)
)

// Error es una negativa que se le enseña tal cual a quien pide.
type Error struct {
	Msg string // en español: es lo que leen la API, el MCP y `jh`
	say func(context.Context) string
}

func (e *Error) Error() string { return e.Msg }

// Dicho es la negativa en el idioma de ctx.
func (e *Error) Dicho(ctx context.Context) string {
	if e.say == nil {
		return e.Msg
	}
	return e.say(ctx)
}

func negativa(say func(context.Context) string) *Error {
	return &Error{Msg: say(enEspanol()), say: say}
}

func enEspanol() context.Context { return idioma.Con(context.Background(), string(idioma.ES)) }

// Jig es lo que comparar pide a jig, todo de solo lectura.
type Jig interface {
	Log(ctx context.Context, project string, from, to uint64, limit int) (jigd.LogResult, error)
	TreePage(ctx context.Context, project string, tx uint64, path string, limit int, after string) (jigd.Tree, error)
	Cat(ctx context.Context, project string, tx uint64, path string) (jigd.CatInfo, error)
	Trunks(ctx context.Context, project string) (jigd.TrunksResult, error)
	ReadFile(ctx context.Context, project string, tx uint64, path string, maxBytes int64) ([]byte, jigd.CatInfo, error)
}

// Store es lo que hace falta leer de la base para nombrar un proyecto.
type Store interface {
	GetOrgBySlug(ctx context.Context, slug string) (store.Organization, error)
	GetOrg(ctx context.Context, id uuid.UUID) (store.Organization, error)
	GetProject(ctx context.Context, arg store.GetProjectParams) (store.Project, error)
	GetProjectByID(ctx context.Context, id uuid.UUID) (store.Project, error)
}

// Target es un proyecto de cualquier organización.
type Target struct {
	Org     store.Organization
	Project store.Project
}

// Path es «organización/proyecto».
func (t Target) Path() string { return t.Org.Slug + "/" + t.Project.Slug }

// May dice si quien pide puede leer el proyecto, con su cuenta y su token. ctx ya ve la organización de ese proyecto.
type May func(ctx context.Context, t Target) bool

// Open busca «organización/proyecto» en cualquier organización y lo entrega solo si may lo deja leer.
func Open(ctx context.Context, q Store, path string, may May) (Target, error) {
	orgSlug, slug, ok := strings.Cut(strings.Trim(strings.TrimSpace(path), "/"), "/")
	if !ok || orgSlug == "" || slug == "" {
		return Target{}, ErrNoProject
	}
	all := rls.Maintenance(ctx, "comparar: el proyecto que se nombra, sea de la organización que sea") // idioma: no
	org, err := q.GetOrgBySlug(all, orgSlug)
	if errors.Is(err, pgx.ErrNoRows) {
		return Target{}, ErrNoProject
	}
	if err != nil {
		return Target{}, err
	}
	p, err := q.GetProject(all, store.GetProjectParams{OrgID: org.ID, Slug: slug})
	if errors.Is(err, pgx.ErrNoRows) {
		return Target{}, ErrNoProject
	}
	if err != nil {
		return Target{}, err
	}
	return admit(ctx, Target{Org: org, Project: p}, may)
}

// Origin es el original de un derivado, si quien pide lo puede leer; si no es un derivado o no lo puede leer, ErrNoWith.
func Origin(ctx context.Context, q Store, derived store.Project, may May) (Target, error) {
	if derived.OriginProjectID == nil {
		return Target{}, ErrNoWith
	}
	all := rls.Maintenance(ctx, "comparar: el original de un derivado") // idioma: no
	p, err := q.GetProjectByID(all, *derived.OriginProjectID)
	if errors.Is(err, pgx.ErrNoRows) {
		return Target{}, ErrNoWith
	}
	if err != nil {
		return Target{}, err
	}
	org, err := q.GetOrg(all, p.OrgID)
	if err != nil {
		return Target{}, err
	}
	t, err := admit(ctx, Target{Org: org, Project: p}, may)
	if errors.Is(err, ErrNoProject) {
		return Target{}, ErrNoWith
	}
	return t, err
}

func admit(ctx context.Context, t Target, may May) (Target, error) {
	if !may(rls.WithOrg(ctx, t.Org.ID), t) {
		return Target{}, ErrNoProject
	}
	return t, nil
}

// Usable dice por qué no se puede leer el código de un proyecto que quien pide sí ve. Se pregunta después de Open: antes,
// contestaría a quien no puede saber ni que existe.
func Usable(t Target) error {
	switch {
	case t.Project.JigdDoubtMs != nil:
		return negativa(func(ctx context.Context) string { return textos.RevisionCompararCompararDudoso.T(ctx, t.Path()) })
	case t.Project.JigdUnlinkedName != nil:
		return negativa(func(ctx context.Context) string { return textos.RevisionCompararCompararDesligado.T(ctx, t.Path()) })
	}
	return nil
}

// Side es un proyecto en un @N de uno de sus troncos.
type Side struct {
	Target
	Trunk string // "" es principal
	Tx    uint64 // 0 solo en un proyecto sin cambios
}

// Ref es el punto del lado: «@12», o «v1@12» en otro tronco.
func (s Side) Ref() string { return jigd.Ref(s.Trunk, s.Tx) }

// on deja en el contexto el tronco del lado: toda lectura de jig de ese lado pasa por aquí.
func (s Side) on(ctx context.Context) context.Context { return jigd.WithTrunk(ctx, s.Trunk) }

// maxTrunkName es lo que mide como mucho el nombre de un tronco (trunks.ValidTrunkName).
const maxTrunkName = 64

// Pin fija el @N de un lado en principal: at, o la punta si es 0.
func Pin(ctx context.Context, jc Jig, t Target, at uint64) (Side, error) {
	return PinTrunk(ctx, jc, t, "", at)
}

// PinTrunk es Pin en el tronco que se nombra ("" o «principal» es principal). Se pregunta después de Open: los nombres de los
// troncos son de quien puede leer el proyecto.
func PinTrunk(ctx context.Context, jc Jig, t Target, trunk string, at uint64) (Side, error) {
	if err := Usable(t); err != nil {
		return Side{}, err
	}
	side := Side{Target: t, Trunk: strings.TrimSpace(trunk)}
	if side.Trunk == jigd.Principal {
		side.Trunk = ""
	}
	if len(side.Trunk) > maxTrunkName {
		return Side{}, negativa(textos.RevisionCompararCompararTroncoNoVale.T)
	}
	var tip uint64
	found := true
	err := tope.Heavy.Await(ctx, waitKeep, func() error {
		if side.Trunk == "" {
			lr, err := jc.Log(side.on(ctx), t.Project.JigdProject, 0, 0, 1)
			tip = lr.Tip
			return err
		}
		list, err := jc.Trunks(jigd.WithTrunk(ctx, ""), t.Project.JigdProject)
		if err != nil {
			return err
		}
		var info jigd.TrunkInfo
		info, found = list.Find(side.Trunk)
		tip = info.Tip
		return nil
	})
	if err != nil {
		return Side{}, err
	}
	if !found {
		return Side{}, negativa(func(ctx context.Context) string {
			return textos.RevisionCompararCompararSinTronco.T(ctx, t.Path(), side.Trunk)
		})
	}
	switch {
	case at == 0:
		at = tip
	case at > tip:
		asked := at
		return Side{}, negativa(func(ctx context.Context) string {
			return textos.RevisionCompararCompararNoExisteAun.T(ctx, t.Path(), jigd.Ref(side.Trunk, asked), jigd.Ref(side.Trunk, tip))
		})
	}
	side.Tx = at
	return side, nil
}

// Pair es lo que se compara: qué tiene Head respecto de Base.
type Pair struct{ Base, Head Side }

// OnPrincipal dice que los dos lados son de principal: de otro tronco no sale una propuesta desde un derivado.
func (p Pair) OnPrincipal() bool { return p.Base.Trunk == "" && p.Head.Trunk == "" }

// Derived dice si Head es un derivado de Base: entonces lo suyo se le puede proponer.
func (p Pair) Derived() bool {
	o := p.Head.Project.OriginProjectID
	return o != nil && *o == p.Base.Project.ID
}

// shared es hasta qué @N los dos lados son el mismo cambio (0: no se sabe): el mismo tronco del mismo proyecto, o un derivado y
// su original, los dos en principal, hasta el corte de la copia. El mismo @N en dos troncos son dos cambios distintos.
func (p Pair) shared() uint64 {
	cut := func(tx *int64) uint64 {
		if tx == nil || *tx < 0 {
			return 0
		}
		return uint64(*tx)
	}
	b, h := p.Base.Project, p.Head.Project
	switch {
	case b.ID == h.ID && p.Base.Trunk == p.Head.Trunk:
		return min(p.Base.Tx, p.Head.Tx)
	case !p.OnPrincipal():
		return 0
	case p.Derived():
		return cut(h.OriginTx)
	case b.OriginProjectID != nil && *b.OriginProjectID == h.ID:
		return cut(b.OriginTx)
	}
	return 0
}

// Las operaciones de un archivo, mirando desde Head.
const (
	OpAdd    = "add"    // está en Head y no en Base
	OpDelete = "delete" // está en Base y no en Head
	OpModify = "modify"
	OpRename = "rename" // está en Base con otra ruta (OldPath); con Edited, además cambió
)

// Change es un archivo que no está igual en los dos lados.
type Change struct {
	Path     string
	Op       string
	BaseSize int64
	HeadSize int64
	ModeOnly bool   // solo cambia el permiso de ejecución
	OldPath  string // en OpRename, la ruta en Base
	Edited   bool   // en OpRename: además cambió
	// content identifica contenido, tipo y permiso, para reconocer un archivo movido.
	content string
}

// Result es la lista de diferencias, ordenada por ruta.
type Result struct {
	Files                    []Change
	Added, Removed, Modified int
	Renamed                  int      // movidos sin cambios; no cuentan como añadidos ni quitados
	Edited                   int      // movidos que además cambiaron; tampoco cuentan como añadidos ni quitados
	Truncated                []string // qué se recortó; vacío: está entero y las cifras son exactas
	TimedOut                 bool     // se recortó por tiempo: otra vez puede salir entero
	said                     []func(context.Context) string
}

// Cuts es Truncated en el idioma de ctx.
func (r Result) Cuts(ctx context.Context) []string {
	if len(r.said) != len(r.Truncated) {
		return r.Truncated
	}
	var out []string
	for _, say := range r.said {
		out = append(out, say(ctx))
	}
	return out
}

// Walk recorre los dos árboles. Los permisos ya se comprobaron (Open).
func Walk(ctx context.Context, jc Jig, p Pair) (Result, error) {
	w := &walker{jc: jc, pair: p, shared: p.shared()}
	limited, cancel := context.WithTimeout(ctx, MaxTime)
	defer cancel()
	err := w.run(limited)
	// El plazo propio recorta; el de la petición (o quien se fue) es un fallo.
	if err != nil && errors.Is(limited.Err(), context.DeadlineExceeded) && ctx.Err() == nil {
		w.cut(func(ctx context.Context) string {
			return textos.RevisionCompararCompararSinTiempo.T(ctx, int(MaxTime/time.Second))
		})
		w.out.TimedOut = true
		err = nil
	}
	if err != nil {
		return Result{}, err
	}
	slices.SortFunc(w.out.Files, func(a, b Change) int { return strings.Compare(a.Path, b.Path) })
	w.out.pairMoved()
	w.out.pairEdited(limited, jc, p)
	return w.out, nil
}

// pairMoved junta un quitado y un añadido de contenido idéntico en un movido. Solo cuando no hay duda: ese contenido se quitó de
// una sola ruta y apareció en una sola.
func (r *Result) pairMoved() {
	gone, came := map[string][]int{}, map[string][]int{}
	for i, f := range r.Files {
		switch {
		case f.content == "":
		case f.Op == OpDelete:
			gone[f.content] = append(gone[f.content], i)
		case f.Op == OpAdd:
			came[f.content] = append(came[f.content], i)
		}
	}
	drop := map[int]bool{}
	for key, from := range gone {
		to := came[key]
		if len(from) != 1 || len(to) != 1 {
			continue
		}
		old, moved := r.Files[from[0]], &r.Files[to[0]]
		moved.Op, moved.OldPath, moved.BaseSize = OpRename, old.Path, old.BaseSize
		drop[from[0]] = true
		r.Added, r.Removed, r.Renamed = r.Added-1, r.Removed-1, r.Renamed+1
	}
	if len(drop) == 0 {
		return
	}
	kept := r.Files[:0]
	for i, f := range r.Files {
		if !drop[i] {
			kept = append(kept, f)
		}
	}
	r.Files = kept
}

// content es la identidad de un archivo con algo dentro; "" si no se puede saber.
func content(e jigd.TreeEntry) string {
	if e.Hash == nil || e.Size == 0 {
		return ""
	}
	return fmt.Sprintf("%s %s %s %d", e.Kind, e.Mode, *e.Hash, e.Size)
}

type walker struct {
	jc      Jig
	pair    Pair
	shared  uint64
	out     Result
	dirs    int
	entries int
	full    bool // ya no cabe nada más
}

type dirJob struct {
	path       string
	base, head bool // en qué lados existe la carpeta
}

func (w *walker) cut(say func(context.Context) string) {
	why := say(enEspanol())
	if !slices.Contains(w.out.Truncated, why) {
		w.out.Truncated = append(w.out.Truncated, why)
		w.out.said = append(w.out.said, say)
	}
}

// list es una carpeta de un lado; last no vacío dice que la carpeta sigue después de ese nombre y no se miró.
func (w *walker) list(ctx context.Context, s Side, dir string) (entries []jigd.TreeEntry, last string, err error) {
	w.dirs++
	var t jigd.Tree
	err = tope.Heavy.Await(ctx, waitKeep, func() (err error) {
		t, err = w.jc.TreePage(s.on(ctx), s.Project.JigdProject, s.Tx, dir, MaxDirEntries, "")
		return err
	})
	if err != nil {
		return nil, "", err
	}
	w.entries += len(t.Entries)
	if t.Next != nil && len(t.Entries) > 0 {
		last = t.Entries[len(t.Entries)-1].Name
	}
	return t.Entries, last, nil
}

func (w *walker) run(ctx context.Context) error {
	stack := []dirJob{{base: true, head: true}}
	for len(stack) > 0 && !w.full {
		job := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if w.dirs >= MaxDirs || w.entries >= MaxEntries {
			dirs := w.dirs
			w.cut(func(ctx context.Context) string { return textos.RevisionCompararCompararArbolGrande.T(ctx, dirs) })
			break
		}
		var base, head []jigd.TreeEntry
		var baseLast, headLast string
		var err error
		if job.base {
			if base, baseLast, err = w.list(ctx, w.pair.Base, job.path); err != nil {
				return err
			}
		}
		if job.head {
			if head, headLast, err = w.list(ctx, w.pair.Head, job.path); err != nil {
				return err
			}
		}
		sub := w.merge(job.path, base, head, baseLast, headLast)
		// Al revés, para que la pila las saque en orden de nombre.
		slices.Reverse(sub)
		stack = append(stack, sub...)
	}
	return nil
}

// merge junta las dos listas de una carpeta, anota los archivos distintos y devuelve las carpetas que hay que abrir.
func (w *walker) merge(dir string, base, head []jigd.TreeEntry, baseLast, headLast string) []dirJob {
	// Con una carpeta cortada en un lado, pasado el último nombre visto no se sabe qué falta: ahí no se compara.
	stop := baseLast
	if headLast != "" && (stop == "" || headLast < stop) {
		stop = headLast
	}
	if stop != "" {
		w.cut(func(ctx context.Context) string {
			return textos.RevisionCompararCompararCarpetaGrande.T(ctx, dir, MaxDirEntries)
		})
	}
	byName := make(map[string]jigd.TreeEntry, len(head))
	names := make([]string, 0, len(base)+len(head))
	for _, e := range head {
		byName[e.Name] = e
		names = append(names, e.Name)
	}
	old := make(map[string]jigd.TreeEntry, len(base))
	for _, e := range base {
		old[e.Name] = e
		if _, ok := byName[e.Name]; !ok {
			names = append(names, e.Name)
		}
	}
	slices.Sort(names)
	var sub []dirJob
	for _, name := range names {
		if stop != "" && name > stop {
			break
		}
		path := name
		if dir != "" {
			path = dir + "/" + name
		}
		a, inBase := old[name]
		b, inHead := byName[name]
		aDir, bDir := inBase && a.Kind == "dir", inHead && b.Kind == "dir"
		if aDir || bDir {
			if aDir && bDir && w.sameDir(a, b) {
				continue
			}
			sub = append(sub, dirJob{path: path, base: aDir, head: bDir})
		}
		inBase, inHead = inBase && !aDir, inHead && !bDir
		switch {
		case inBase && inHead:
			sameText := a.Kind == b.Kind && a.Size == b.Size && a.Hash != nil && b.Hash != nil && *a.Hash == *b.Hash
			if !sameText || a.Mode != b.Mode {
				w.add(Change{Path: path, Op: OpModify, BaseSize: a.Size, HeadSize: b.Size, ModeOnly: sameText})
			}
		case inHead:
			w.add(Change{Path: path, Op: OpAdd, HeadSize: b.Size, content: content(b)})
		case inBase:
			w.add(Change{Path: path, Op: OpDelete, BaseSize: a.Size, content: content(a)})
		}
	}
	return sub
}

// sameDir dice que dos carpetas son la misma sin abrirlas: su último cambio es el mismo y es anterior al punto hasta el que los
// dos lados comparten historia. jig no da huella de carpeta.
func (w *walker) sameDir(a, b jigd.TreeEntry) bool {
	return w.shared > 0 && a.LastTx > 0 && a.LastTx == b.LastTx && a.LastTx <= w.shared && a.Size == b.Size && a.Files == b.Files
}

func (w *walker) add(c Change) {
	if len(w.out.Files) >= MaxFiles {
		w.full = true
		w.cut(func(ctx context.Context) string { return textos.RevisionCompararCompararDemasiados.T(ctx, MaxFiles) })
		return
	}
	w.out.Files = append(w.out.Files, c)
	switch c.Op {
	case OpAdd:
		w.out.Added++
	case OpDelete:
		w.out.Removed++
	default:
		w.out.Modified++
	}
}
