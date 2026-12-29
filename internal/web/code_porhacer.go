package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/codesearch"
	"jighub/internal/jigd"
	"jighub/internal/porhacer"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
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

// issueFrom es la dirección de «Abrir issue» sobre una línea: el texto como título y el enlace permanente en el cuerpo.
func (s *Server) issueFrom(base, perma string, m porhacer.Mark) string {
	full := strings.TrimRight(s.cfg.BaseURL, "/") + perma
	if u, err := url.Parse(s.cfg.BaseURL); err != nil || !vcodigo.DottedHost.MatchString(u.Host) {
		full = "<" + full + ">" // sin dominio con punto la dirección suelta no se enlaza
	}
	title := []rune(m.Path + ":" + strconv.Itoa(m.Line) + " " + m.Text)
	if len(title) > 120 {
		title = append(title[:119], '…')
	}
	return base + "/issues/nuevo?" + url.Values{"titulo": {string(title)}, "cuerpo": {full + "\n"}}.Encode()
}

func (s *Server) codeMarks(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "codigo", textos.CodigoEditarTodoFixme.T(ctx), vbase.Crumb{Label: textos.CodigoEditarTodoFixme.T(ctx)})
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
	status := http.StatusOK
	if vm.Failed {
		status = http.StatusServiceUnavailable
	}
	s.render(w, r, status, vcodigo.MarksPage(vm))
}

func (s *Server) buildMarksVM(ctx context.Context, r *http.Request, ref vbase.ProjectRef, u *store.User, pg vbase.Page) (vcodigo.MarksVM, error) {
	p := ref.Project
	q := r.URL.Query()
	vm := vcodigo.MarksVM{Page: pg, Base: ref.Base(), Tx: pg.Status.Tip, Tag: q.Get("marca")}
	vm.Title = textos.CodigoEditarTodoFixme.T(ctx) + " · " + p.Name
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
	problem := func(text string) (vcodigo.MarksVM, error) {
		vm.Problem = text
		return vm, nil
	}
	m, ok := porhacer.Matcher(vm.Tag)
	if !ok {
		vm.Tag = ""
		return problem(textos.CodigoEditarSoloMarcas.T(ctx))
	}
	dir, err := cleanPath(q.Get("ruta"))
	if err != nil {
		return problem(textos.CodigoEditarRutaNoVale.T(ctx))
	}
	vm.Dir = dir
	if en := strings.TrimSpace(q.Get("en")); en != "" {
		trunk, n, latest, ok := parseTxRef(en, vm.Trunk)
		if !ok || trunk != vm.Trunk || !latest && (n == 0 || n > tip) {
			return problem(textos.CodigoEditarEscribeN.T(ctx, tip))
		}
		if !latest {
			vm.Tx = n
		}
	}
	if s.pool == nil || vm.Tx == 0 {
		return problem(textos.CodigoEditarSinCodigo.T(ctx))
	}
	busy := func(err error) (vcodigo.MarksVM, error) {
		switch {
		case errors.Is(err, codesearch.ErrBusy):
			return problem(textos.CodigoEditarBusquedas.T(ctx))
		case errors.Is(err, codesearch.ErrQuota):
			return problem(textos.CodigoEditarMuchoTiempo.T(ctx, codesearch.QuotaHintFor(ctx, err)))
		case errors.Is(err, codesearch.ErrNoSearch):
			vm.Failed = true
			return problem(textos.CodigoBuscaNoEngine.T(ctx))
		case errors.Is(err, codesearch.ErrSearch):
			slog.WarnContext(ctx, "marcas TODO: el buscador no contestó", "proyecto", p.Slug, "error", err)
			vm.Failed = true
			return problem(textos.CodigoBuscaFailed.T(ctx))
		}
		return vm, err
	}
	if err := codesearch.Refused(ctx); err != nil {
		return busy(err)
	}
	snap, done, err := s.textSnapshot(ctx, p, vm.Tx)
	switch {
	case errors.Is(err, codesearch.ErrListTooBig):
		return problem(textos.CodigoEditarMuchosArchivos.T(ctx))
	case errors.Is(err, codesearch.ErrListBusy):
		return problem(textos.CodigoEditarOtrosGrandes.T(ctx))
	case err != nil:
		return vm, err
	}
	defer done()
	files, _, err := codesearch.Select(ctx, codesearch.Filters{}, snap.Files)
	if err != nil {
		return busy(err)
	}
	res, err := codesearch.Search(ctx, codesearch.Request{Files: porhacer.InDir(files, vm.Dir), Matcher: m,
		MaxMatches: porhacer.MaxMarks, Engine: codesearch.EngineFor(s.jd, p.JigdProject, vm.Tx, vm.Trunk, len(snap.Files))})
	if err != nil {
		return busy(err)
	}
	marks, more := porhacer.Collect(res)
	vm.Total, vm.More = len(marks), more
	vm.Partial = res.Slow
	vm.Pages = max(1, (len(marks)+porhacer.PageSize-1)/porhacer.PageSize)
	vm.Pg = 1
	if n, err := strconv.Atoi(q.Get("pagina")); err == nil && n >= 1 {
		vm.Pg = min(n, vm.Pages)
	}
	if vm.Pg > 1 {
		vm.PrevURL = vm.PageURL(vm.Pg - 1)
	}
	if vm.Pg < vm.Pages {
		vm.NextURL = vm.PageURL(vm.Pg + 1)
	}
	page := marks[min((vm.Pg-1)*porhacer.PageSize, len(marks)):min(vm.Pg*porhacer.PageSize, len(marks))]
	vm.Unsigned = porhacer.Sign(ctx, page, vm.Tx, func(ctx context.Context, path string, tx uint64) (jigd.BlameResult, error) {
		return s.jd.Blame(ctx, p.JigdProject, path, tx)
	})
	l := vbase.CodeLinks{Base: ref.Base(), Trunk: vm.Trunk, Tx: vm.Tx}
	canOpen := u != nil && vbase.IssuesOn(pg)
	for _, mark := range page {
		if n := len(vm.Files); n == 0 || vm.Files[n-1].Path != mark.Path {
			vm.Files = append(vm.Files, vcodigo.MarkFileVM{Path: mark.Path, Href: l.PermaFile(mark.Path)})
		}
		row := vcodigo.MarkRow{Mark: mark, Href: l.PermaFile(mark.Path) + "#L" + strconv.Itoa(mark.Line)}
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
