package web

// Comparar este proyecto con otro, o un derivado con su original (docs/diseno/COMPARAR-PROYECTOS.md). El diff lo pinta la isla
// de siempre sobre comparar-con/diff.json. Pide sesión: recorre dos árboles enteros. Los permisos de los dos lados se deciden
// antes de pedir nada a jig.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/authz"
	"jighub/internal/comparar"
	"jighub/internal/jigd"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// CompareProjectsVM es la página de comparar con otro proyecto.
type CompareProjectsVM struct {
	Page
	Ref ProjectRef
	// With, At y WithAt son lo escrito en el formulario.
	With, At, WithAt string
	// Trunk y WithTrunk son el tronco de cada lado; "" es principal.
	Trunk, WithTrunk string
	// Trunks y WithTrunks son los troncos de versión de cada lado, para sugerirlos.
	Trunks, WithTrunks []string
	Error              string
	// Ready: la comparación se hizo y lo de abajo vale.
	Ready                    bool
	Tx, WithTx               uint64
	WithHref                 string
	Added, Removed, Modified int
	Renamed, Edited          int
	// Others son los proyectos que quien mira puede leer, para elegir sin escribir.
	Others    []string
	Truncated []string
	Src       string
	// View es la página de un archivo de este lado, con {path}: el diff enlaza «Ver archivo».
	View     string
	SwapHref string
	// ProposeHref va si este proyecto es un derivado del otro y quien mira puede proponer desde él.
	ProposeHref string
}

// walked es la lista ya recorrida. Lo que se cortó por tiempo se guarda poco, para volver a intentarlo.
type walked struct{ Result comparar.Result }

func (w walked) Lasts() time.Duration {
	if w.Result.TimedOut {
		return time.Minute
	}
	return 0
}

func (s *Server) compareMay(u *store.User) comparar.May {
	return func(ctx context.Context, t comparar.Target) bool {
		if !s.canView(ctx, t.Project, u) {
			return false
		}
		blocked, err := s.needsLogin(ctx, t.Org, actorOf(u))
		return err == nil && !blocked
	}
}

// compareAsk es lo que pide la dirección.
type compareAsk struct {
	with             string
	at, withAt       uint64
	trunk, withTrunk string
}

func compareParams(r *http.Request) (compareAsk, bool) {
	q := r.URL.Query()
	ask := compareAsk{with: strings.Trim(strings.TrimSpace(q.Get("con")), "/"),
		trunk: strings.TrimSpace(q.Get("tronco")), withTrunk: strings.TrimSpace(q.Get("con_tronco"))}
	for key, into := range map[string]*uint64{"en": &ask.at, "con_en": &ask.withAt} {
		v := strings.TrimPrefix(strings.TrimSpace(q.Get(key)), "@")
		if v == "" {
			continue
		}
		n, err := strconv.ParseUint(v, 10, 63)
		if err != nil || n == 0 {
			return ask, false
		}
		*into = n
	}
	return ask, true
}

// comparePair decide los permisos y fija los dos @N.
func (s *Server) comparePair(ctx context.Context, ref ProjectRef, u *store.User, ask compareAsk) (comparar.Pair, error) {
	var pair comparar.Pair
	may := s.compareMay(u)
	var with comparar.Target
	var err error
	if ask.with != "" {
		with, err = comparar.Open(ctx, s.q, ask.with, may)
	} else {
		with, err = comparar.Origin(ctx, s.q, ref.Project, may)
	}
	if err != nil {
		return pair, err
	}
	if pair.Head, err = comparar.PinTrunk(ctx, s.jd, comparar.Target{Org: ref.Org, Project: ref.Project}, ask.trunk, ask.at); err != nil {
		return pair, err
	}
	pair.Base, err = comparar.PinTrunk(ctx, s.jd, with, ask.withTrunk, ask.withAt)
	return pair, err
}

// compareWalk recorre los árboles una vez por par de @N, que no cambian.
func (s *Server) compareWalk(ctx context.Context, pair comparar.Pair) (comparar.Result, error) {
	key := "cmpproj:" + pair.Head.Project.ID.String() + ":" + pair.Head.Ref() + ":" + pair.Base.Project.ID.String() + ":" + pair.Base.Ref()
	got, err := memoFixed(s.cache, key, func() (walked, error) {
		res, err := comparar.Walk(context.WithoutCancel(ctx), s.jd, pair)
		return walked{res}, err
	})
	return got.Result, err
}

// comparisonQuery es la consulta que compara head (en la dirección) con base, que se nombra en `con`.
func comparisonQuery(with string, head, base comparar.Side) string {
	q := url.Values{"con": {with}}
	for key, v := range map[string]string{"tronco": head.Trunk, "con_tronco": base.Trunk} {
		if v != "" {
			q.Set(key, v)
		}
	}
	for key, tx := range map[string]uint64{"en": head.Tx, "con_en": base.Tx} {
		if tx > 0 {
			q.Set(key, strconv.FormatUint(tx, 10))
		}
	}
	return q.Encode()
}

// versionTrunks son los nombres de los troncos de versión de p, para sugerirlos; a quien no puede leer p no se le llama.
func (s *Server) versionTrunks(ctx context.Context, p store.Project) []string {
	res, err := s.trunkList(ctx, p)
	if err != nil {
		return nil
	}
	var out []string
	for _, t := range res.Trunks {
		if t.Name != jigd.Principal {
			out = append(out, t.Name)
		}
	}
	return out[:min(len(out), maxChoices)]
}

// movedFrom es la ruta que file tenía en Base si la lista lo dio como movido y cambiado; si no, file. La lista ya está guardada.
func (s *Server) movedFrom(ctx context.Context, pair comparar.Pair, file string) string {
	res, err := s.compareWalk(ctx, pair)
	if err != nil {
		return file
	}
	for _, c := range res.Files {
		if c.Edited && c.Path == file {
			return c.OldPath
		}
	}
	return file
}

// maxChoices son los proyectos que ofrece la lista; cualquier otro se puede escribir.
const maxChoices = 500

// compareChoices son los demás proyectos que u puede leer, por nombre. Sin ellos la página sigue valiendo: se escribe.
func (s *Server) compareChoices(ctx context.Context, ref ProjectRef, u *store.User) []string {
	projects, _ := s.visibleProjects(ctx, u)
	orgs, err := s.orgsOf(ctx, projects)
	if err != nil {
		return nil
	}
	var out []string
	for _, p := range projects {
		if org, ok := orgs[p.OrgID]; ok && p.ID != ref.Project.ID && p.JigdUnlinkedName == nil {
			out = append(out, org.Slug+"/"+p.Slug)
		}
	}
	slices.Sort(out)
	return out[:min(len(out), maxChoices)]
}

// compareRefusal es el estado y el texto de una negativa; false si es un fallo que no se le explica así.
func compareRefusal(err error) (int, string, bool) {
	var said *comparar.Error
	switch {
	case errors.Is(err, comparar.ErrNoProject), errors.Is(err, comparar.ErrNoFile):
		return http.StatusNotFound, err.Error(), true
	case errors.As(err, &said):
		return http.StatusUnprocessableEntity, said.Msg, true
	}
	return 0, "", false
}

func (s *Server) compareProjects(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		s.toLogin(w, r)
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	vm := CompareProjectsVM{Ref: ref, With: q.Get("con"), At: q.Get("en"), WithAt: q.Get("con_en"), Trunk: q.Get("tronco"), WithTrunk: q.Get("con_tronco")}
	vm.Page = s.lite(w, r, ref, u, "tronco", "Comparar proyectos", Crumb{Label: "Comparar proyectos"})
	vm.Others = s.compareChoices(ctx, ref, u)
	vm.Trunks = s.versionTrunks(ctx, ref.Project)
	ask, ok := compareParams(r)
	if !ok {
		vm.Error = "Cada cambio se escribe como un número, por ejemplo @12."
		s.render(w, r, http.StatusBadRequest, compareProjectsPage(vm))
		return
	}
	pair, err := s.comparePair(ctx, ref, u, ask)
	switch {
	case errors.Is(err, comparar.ErrNoWith): // sin elegir todavía
		s.render(w, r, http.StatusOK, compareProjectsPage(vm))
		return
	case err != nil:
		if status, msg, said := compareRefusal(err); said {
			vm.Error = msg
			s.render(w, r, status, compareProjectsPage(vm))
			return
		}
		s.jigdFail(w, r, err)
		return
	}
	res, err := s.compareWalk(ctx, pair)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	base := pair.Base.Path()
	vm.Ready, vm.With, vm.Tx, vm.WithTx = true, base, pair.Head.Tx, pair.Base.Tx
	vm.WithHref = ProjectRef{Org: pair.Base.Org, Project: pair.Base.Project}.Base()
	vm.Added, vm.Removed, vm.Modified, vm.Truncated = res.Added, res.Removed, res.Modified, res.Truncated
	vm.Renamed, vm.Edited = res.Renamed, res.Edited
	vm.Trunk, vm.WithTrunk = pair.Head.Trunk, pair.Base.Trunk
	vm.WithTrunks = s.versionTrunks(rls.WithOrg(ctx, pair.Base.Org.ID), pair.Base.Project)
	vm.Src = ref.Base() + "/comparar-con/diff.json?" + comparisonQuery(base, pair.Head, pair.Base)
	_, at := inTrunk(ctx, ref, pair.Head.Trunk)
	vm.View = viewAt(&at, pair.Head.Tx)
	vm.SwapHref = vm.WithHref + "/comparar-con?" + comparisonQuery(ref.Org.Slug+"/"+ref.Project.Slug, pair.Base, pair.Head)
	if pair.Derived() && pair.OnPrincipal() && !pair.Base.Project.ArchivedAt.Valid && s.canWriteThere(ctx, pair.Head.Project, u) &&
		s.can(rls.WithOrg(ctx, pair.Base.Org.ID), u, authz.ProjectPropose, ProjectRef{Org: pair.Base.Org, Project: pair.Base.Project}) {
		vm.ProposeHref = vm.WithHref + "/propuestas/nueva?derivado=" + url.QueryEscape(ref.Org.Slug+"/"+ref.Project.Slug)
	}
	s.render(w, r, http.StatusOK, compareProjectsPage(vm))
}

// compareFail contesta en JSON a un fallo de comparar.
func (s *Server) compareFail(ctx context.Context, w http.ResponseWriter, err error) {
	if status, msg, said := compareRefusal(err); said {
		s.writeJSON(w, status, map[string]string{"error": msg})
		return
	}
	if errors.Is(err, comparar.ErrNoWith) {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	s.writeJSON(w, http.StatusBadGateway, map[string]string{"error": ownFault(ctx, "No pudimos comparar los proyectos.", err)})
}

// compareProjectsJSON es el diff con el contrato de la isla: la lista, ?archivo= el diff de uno, ?celdas=1 por celdas y
// ?imagen=1 antes y después (comparar_proyectos_imagenes.go).
func (s *Server) compareProjectsJSON(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		s.writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Entra para comparar proyectos."})
		return
	}
	ctx := r.Context()
	fail := func(err error) { s.compareFail(ctx, w, err) }
	ask, ok := compareParams(r)
	file, err := cleanPath(r.URL.Query().Get("archivo"))
	if !ok || err != nil {
		s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Petición inválida."})
		return
	}
	// Los permisos se miran en cada petición, también para lo que ya está guardado.
	pair, err := s.comparePair(ctx, ref, u, ask)
	if err != nil {
		fail(err)
		return
	}
	if s.colourOff(w, r) {
		return
	}
	switch {
	case r.URL.Query().Get("imagen") != "":
		s.compareImageJSON(ctx, w, pair, file)
	case r.URL.Query().Get("celdas") != "":
		if cellsKind(file) == "" {
			s.writeJSON(w, http.StatusBadRequest, map[string]string{"error": "ruta inválida"})
			return
		}
		res, err := comparar.CellsMoved(ctx, s.jd, pair, s.movedFrom(ctx, pair, file), file)
		if err != nil {
			fail(err)
			return
		}
		s.writeBuiltJSON(ctx, w, res)
	case file != "":
		d, _, err := comparar.DiffMoved(ctx, s.jd, pair, s.movedFrom(ctx, pair, file), file)
		if err != nil {
			fail(err)
			return
		}
		if wantsColour(r) {
			s.writeColour(w, ctx, "private, max-age=86400", file, "", d.Diff)
			return
		}
		out := jigd.Diff{Files: []jigd.FileDiff{comparedFile(d)}, Added: d.Added, Removed: d.Removed}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = diffJSON(w, out)
	default:
		s.comparisonList(ctx, w, pair, fail)
	}
}

// comparisonList es la lista entera: los primeros archivos con su diff y el resto pendientes de pedirse.
func (s *Server) comparisonList(ctx context.Context, w http.ResponseWriter, pair comparar.Pair, fail func(error)) {
	res, err := s.compareWalk(ctx, pair)
	if err != nil {
		fail(err)
		return
	}
	diffs, err := comparar.Diffs(ctx, s.jd, pair, res.Files)
	if err != nil {
		fail(err)
		return
	}
	files := make([]islandFile, 0, len(diffs))
	added, removed := 0, 0
	for _, d := range diffs {
		f := islandFile{Path: d.Path, OldPath: d.OldPath, Op: d.Op, Added: d.Added, Removed: d.Removed, Diff: d.Diff, Note: d.Note, Binary: d.Binary,
			Image: isImageName(d.Path), Cells: cellsKind(d.Path), Hash: fileHash(comparedFile(d)), Generated: isGenerated(d.Path)}
		f.Truncated = d.Note == comparar.NoteTooBig
		if d.Note == comparar.NoteNotAsked { // la isla lo pide al elegirlo
			f.Pending, f.Note = true, ""
		}
		added, removed = added+d.Added, removed+d.Removed
		files = append(files, f)
	}
	s.writeBuiltJSON(ctx, w, map[string]any{"files": files, "added": added, "removed": removed, "label": jigd.DiffLabel{}})
}

func comparedFile(d comparar.FileDiff) jigd.FileDiff {
	return jigd.FileDiff{Path: d.Path, OldPath: d.OldPath, Op: d.Op, Diff: d.Diff, Added: d.Added, Removed: d.Removed, Binary: d.Binary, Note: d.Note}
}
