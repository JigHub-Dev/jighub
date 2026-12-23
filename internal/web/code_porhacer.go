package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"jighub/internal/codesearch"
	"jighub/internal/escritura"
	"jighub/internal/jigd"
	"jighub/internal/porhacer"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// `/{org}/{proj}/por-hacer`: los TODO y FIXME del código de principal (con `?tronco=`, del de otro tronco), con el cambio y el agente que escribió cada uno, y desde
// cada línea «Abrir issue» (internal/porhacer; docs/diseno/CODIGO-POR-HACER.md). Cuesta como una búsqueda de texto y lleva sus
// mismos huecos, cuota y memoria.

// scanGate es searchGate para una búsqueda que no viene de ?q=.
func (s *Server) scanGate(next http.Handler) http.HandlerFunc {
	heavy := s.heavy(fixed(searchMemory), next)
	return func(w http.ResponseWriter, r *http.Request) {
		if _, _, anon := tope.Who(r.Context()); anon {
			s.visitorSearch(w, r, next)
			return
		}
		accountSearch(w, r, next, heavy)
	}
}

// MarkRow es una línea de la lista.
type MarkRow struct {
	porhacer.Mark
	Href      string // la línea, con su @N
	OpenIssue string // «Abrir issue» con el enlace puesto; "" si no puede
	Change    string // la página del cambio que la escribió, en su tronco
}

// MarkFileVM son las marcas seguidas de un archivo.
type MarkFileVM struct {
	Path string
	Href string
	Rows []MarkRow
}

// MarksVM es el dato de la página.
type MarksVM struct {
	Page
	Base      string
	Trunk     string // "" es principal
	Tx        uint64
	Dir, Tag  string
	Files     []MarkFileVM
	Total     int
	More      bool // hay más de las que se recogen
	Partial   bool // faltan archivos por mirar
	Unsigned  bool // alguna sin autoría
	Indexing  bool
	PollURL   string
	Problem   string
	Pg, Pages int
	PrevURL   string
	NextURL   string
}

func (vm MarksVM) pageURL(n int) string {
	q := url.Values{}
	if vm.Dir != "" {
		q.Set("ruta", vm.Dir)
	}
	if vm.Tag != "" {
		q.Set("marca", vm.Tag)
	}
	q.Set("en", at(vm.Tx))
	if vm.Trunk != "" {
		q.Set("tronco", vm.Trunk)
	}
	if n > 1 {
		q.Set("pagina", strconv.Itoa(n))
	}
	return vm.Base + "/por-hacer?" + q.Encode()
}

// point es el @N con su tronco delante si no es principal.
func (vm MarksVM) point(n uint64) string { return escritura.Point(vm.Trunk, n) }

var dottedHost = regexp.MustCompile(`\.[a-z]+(:\d+)?$`)

// issueFrom es la dirección de «Abrir issue» sobre una línea: el texto como título y el enlace permanente en el cuerpo.
func (s *Server) issueFrom(base, perma string, m porhacer.Mark) string {
	full := strings.TrimRight(s.cfg.BaseURL, "/") + perma
	if u, err := url.Parse(s.cfg.BaseURL); err != nil || !dottedHost.MatchString(u.Host) {
		full = "<" + full + ">" // sin dominio con punto la dirección suelta no se enlaza
	}
	title := []rune(m.Path + ":" + strconv.Itoa(m.Line) + " " + m.Text)
	if len(title) > 120 {
		title = append(title[:119], '…')
	}
	return base + "/issues/nuevo?" + url.Values{"titulo": {string(title)}, "cuerpo": {full + "\n"}}.Encode()
}

func (s *Server) codeMarks(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "codigo", "TODO y FIXME", Crumb{Label: "TODO y FIXME"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm, err := s.buildMarksVM(ctx, r, ref, u, pg)
	codesearch.Leave(ctx)
	tope.Heavy.Yield(r.Context(), searchPageMemory)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	s.render(w, r, http.StatusOK, marksPage(vm))
}

func (s *Server) buildMarksVM(ctx context.Context, r *http.Request, ref ProjectRef, u *store.User, pg Page) (MarksVM, error) {
	p := ref.Project
	q := r.URL.Query()
	vm := MarksVM{Page: pg, Base: ref.Base(), Tx: pg.Status.Tip, Tag: q.Get("marca")}
	vm.Title = "TODO y FIXME · " + p.Name
	tip := pg.Status.Tip
	if name := s.otroTronco(r, p, q.Get("en")); name != "" {
		t, found, err := s.trunkInfo(ctx, p, name)
		if err != nil {
			return vm, err
		}
		if found {
			vm.Trunk, tip, vm.Tx = name, t.Tip, t.Tip
			ctx, ref = inTrunk(ctx, ref, name)
		}
	}
	problem := func(text string) (MarksVM, error) {
		vm.Problem = text
		return vm, nil
	}
	m, ok := porhacer.Matcher(vm.Tag)
	if !ok {
		vm.Tag = ""
		return problem("Las marcas que se buscan son TODO y FIXME.")
	}
	dir, err := cleanPath(q.Get("ruta"))
	if err != nil {
		return problem("Esa ruta no vale.")
	}
	vm.Dir = dir
	if en := strings.TrimSpace(q.Get("en")); en != "" {
		trunk, n, latest, ok := parseTxRef(en, vm.Trunk)
		if !ok || trunk != vm.Trunk || !latest && (n == 0 || n > tip) {
			return problem("Escribe un @N del tronco, hasta @" + strconv.FormatUint(tip, 10) + ".")
		}
		if !latest {
			vm.Tx = n
		}
	}
	if s.pool == nil || vm.Tx == 0 {
		return problem("Aquí no hay código en el que buscar.")
	}
	busy := func(err error) (MarksVM, error) {
		switch {
		case errors.Is(err, codesearch.ErrBusy):
			return problem("Hay demasiadas búsquedas a la vez. Espera unos segundos y vuelve a intentarlo.")
		case errors.Is(err, codesearch.ErrQuota):
			return problem("Has gastado mucho tiempo de búsqueda. " + codesearch.QuotaHint(err))
		}
		return vm, err
	}
	if err := codesearch.Refused(ctx); err != nil {
		return busy(err)
	}
	snap, done, err := s.textSnapshot(ctx, p, vm.Tx)
	switch {
	case errors.Is(err, codesearch.ErrListTooBig):
		return problem("Este proyecto tiene demasiados archivos para buscar en él.")
	case errors.Is(err, codesearch.ErrListBusy):
		return problem("El servidor está ocupado con otros proyectos grandes. Espera unos segundos.")
	case err != nil:
		return vm, err
	}
	defer done()
	files, _, err := codesearch.Select(ctx, codesearch.Filters{}, snap.Files)
	if err != nil {
		return busy(err)
	}
	prog, ready := s.textIndex(ctx, p, snap, vm.Trunk == "" && vm.Tx == tip) // otro tronco no desplaza a la punta
	if !ready {
		vm.Indexing, vm.PollURL = true, vm.pageURL(1)
		return vm, nil
	}
	res, err := codesearch.Search(ctx, s.pool, codesearch.Request{Project: p.ID, Files: porhacer.InDir(files, vm.Dir), Matcher: m,
		MaxMatches: porhacer.MaxMarks})
	if err != nil {
		return busy(err)
	}
	marks, more := porhacer.Collect(res)
	vm.Total, vm.More = len(marks), more
	vm.Partial = res.Slow || res.Broken > 0 || res.Unindexed > 0 || prog.Left > 0
	vm.Pages = max(1, (len(marks)+porhacer.PageSize-1)/porhacer.PageSize)
	vm.Pg = 1
	if n, err := strconv.Atoi(q.Get("pagina")); err == nil && n >= 1 {
		vm.Pg = min(n, vm.Pages)
	}
	if vm.Pg > 1 {
		vm.PrevURL = vm.pageURL(vm.Pg - 1)
	}
	if vm.Pg < vm.Pages {
		vm.NextURL = vm.pageURL(vm.Pg + 1)
	}
	page := marks[min((vm.Pg-1)*porhacer.PageSize, len(marks)):min(vm.Pg*porhacer.PageSize, len(marks))]
	vm.Unsigned = porhacer.Sign(ctx, page, vm.Tx, func(ctx context.Context, path string, tx uint64) (jigd.BlameResult, error) {
		return s.jd.Blame(ctx, p.JigdProject, path, tx)
	})
	l := codeLinks{Base: ref.Base(), Trunk: vm.Trunk, Tx: vm.Tx}
	canOpen := u != nil && issuesOn(pg)
	for _, mark := range page {
		if n := len(vm.Files); n == 0 || vm.Files[n-1].Path != mark.Path {
			vm.Files = append(vm.Files, MarkFileVM{Path: mark.Path, Href: l.PermaFile(mark.Path)})
		}
		row := MarkRow{Mark: mark, Href: l.PermaFile(mark.Path) + "#L" + strconv.Itoa(mark.Line)}
		if mark.Tx > 0 {
			row.Change = ref.TxHref(mark.Tx)
		}
		if canOpen {
			row.OpenIssue = s.issueFrom(ref.Base(), row.Href, mark)
		}
		f := &vm.Files[len(vm.Files)-1]
		f.Rows = append(f.Rows, row)
	}
	return vm, nil
}
