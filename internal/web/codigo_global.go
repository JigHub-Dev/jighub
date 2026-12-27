package web

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/codesearch"
	"jighub/internal/idioma"
	"jighub/internal/jobs"
	"jighub/internal/mensaje"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// `/buscar/codigo`: la búsqueda de texto en el código de todos los proyectos que quien mira puede leer (internal/codesearch,
// global.go; docs/diseno/BUSQUEDA-ENTRE-PROYECTOS.md). Pide sesión. El hueco, la memoria y la cuota son los de la búsqueda de
// texto de un proyecto (globalCodeGate, memoria.go).

// trunkSearchHref es la búsqueda de una consulta con tronco: y proyecto: en la página de ese proyecto; "" si no es de esas.
func trunkSearchHref(vm vcodigo.GlobalCodeVM, q string) string {
	noTrunk, trunk := codesearch.SplitTrunk(q)
	if trunk == "" {
		return ""
	}
	rest, rng := codesearch.SplitRange(noTrunk)
	org, slug, found := strings.Cut(rng.Project, "/")
	if !found {
		org, slug = rng.Org, rng.Project
	}
	if org == "" || slug == "" {
		return ""
	}
	v := vm.Params(rest)
	v.Del("nombres")
	v.Set("modo", "texto")
	v.Set("tronco", trunk)
	return "/" + url.PathEscape(org) + "/" + url.PathEscape(slug) + "/buscar?" + v.Encode()
}

func (s *Server) globalCode(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	q := r.URL.Query()
	after := q.Get("desde")
	vm := vcodigo.GlobalCodeVM{Q: strings.TrimSpace(q.Get("q")), Regex: q.Get("re") == "1", Case: q.Get("may") == "1", Word: q.Get("pal") == "1",
		Names: q.Get("nombres") == "1"}
	vm.Page = s.liteUser(w, r, &u, "inicio", textos.CodigoBuscaSearchCode.T(ctx), vbase.Crumb{Label: textos.CodigoBuscaSearch.T(ctx), Href: "/buscar"}, vbase.Crumb{Label: textos.CodigoBuscaCodeHead.T(ctx)})
	if vm.Q == "" {
		s.render(w, r, http.StatusOK, vcodigo.GlobalCodePage(vm))
		return
	}
	// «símbolo:Nombre» sin proyecto: no es texto que buscar, sino definiciones en todos los proyectos.
	if to := symbolFilterHref("/buscar", q); to != "" {
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	// Otro tronco se busca en la página de su proyecto, que ya sabe leerlo; sin proyecto:, Everywhere dice qué falta.
	if href := trunkSearchHref(vm, vm.Q); href != "" {
		http.Redirect(w, r, href, http.StatusSeeOther)
		return
	}
	var res codesearch.Across
	var named codesearch.FilesAcross
	var err error
	if vm.Names {
		named, err = codesearch.FilesEverywhere(ctx, s.authz, s.q, s.jd, actorOf(&u), vm.Q, after)
	} else {
		res, err = codesearch.Everywhere(ctx, s.authz, s.q, s.pool, s.jd, actorOf(&u),
			codesearch.AcrossQuery{Raw: vm.Q, Regex: vm.Regex, Case: vm.Case, Word: vm.Word, After: after})
	}
	codesearch.Leave(ctx) // ya no busca: quien lea despacio la página no retiene el hueco
	tope.Heavy.Yield(ctx, searchPageMemory)
	if err != nil {
		var query *codesearch.QueryError
		var syntax *codesearch.SyntaxError
		var unknown *codesearch.UnknownLangError
		switch {
		case errors.As(err, &query):
			vm.ErrReason, vm.ErrHint = query.Explica(ctx)
		case errors.As(err, &syntax):
			vm.ErrReason, vm.ErrHint = syntax.Explica(ctx)
		case errors.As(err, &unknown):
			sep := "», «"
			if idioma.Actual(ctx) == idioma.EN {
				sep = "”, “"
			}
			vm.ErrReason = textos.CodigoBuscaUnknownLangHead.T(ctx, strings.Join(unknown.Langs, sep))
			vm.ErrHint = textos.CodigoBuscaUnknownLangHint.T(ctx)
		case errors.Is(err, codesearch.ErrBusy):
			vm.ErrReason, vm.ErrHint = textos.CodigoBuscaBusyHead.T(ctx), textos.CodigoBuscaWaitRetry.T(ctx)
		case errors.Is(err, codesearch.ErrQuota):
			vm.ErrReason, vm.ErrHint = textos.CodigoBuscaSpentHead.T(ctx), codesearch.QuotaHintFor(ctx, err)
		default:
			s.jigdFail(w, r, err)
			return
		}
		s.render(w, r, limitStatus(w, r, err, http.StatusOK), vcodigo.GlobalCodePage(vm))
		return
	}
	if vm.Names {
		s.render(w, r, http.StatusOK, vcodigo.GlobalCodePage(globalNamesResult(ctx, vm, named, after)))
		return
	}
	s.indexMissingText(ctx, res)
	vm = globalCodeResult(ctx, vm, res, after)
	s.signGlobalCode(ctx, vm.Projects, res.Hits)
	s.render(w, r, http.StatusOK, vcodigo.GlobalCodePage(vm))
}

// signGlobalCode firma el último cambio de cada archivo hallado; hay un proyecto de vm por cada acierto, en su orden.
func (s *Server) signGlobalCode(ctx context.Context, projects []vcodigo.GlobalCodeProjectVM, hits []codesearch.ProjectHits) {
	for i, h := range hits {
		lasts := make([]*vbase.LastChange, len(projects[i].Files))
		for k, f := range projects[i].Files {
			lasts[k] = f.Last
		}
		s.signLast(rls.WithOrg(ctx, h.Project.OrgID), h.Project.ID, lasts...)
	}
}

// indexMissingText pide el índice de los proyectos que no se pudieron mirar por no tenerlo, o lo tienen a medias: una búsqueda
// posterior ya los mira enteros.
func (s *Server) indexMissingText(ctx context.Context, res codesearch.Across) {
	for _, x := range res.Unsearched {
		if x.NoIndex {
			s.enqueueMissingText(ctx, x.Project)
		}
	}
	for _, x := range res.Stale {
		s.enqueueMissingText(ctx, x.Project)
	}
}

// enqueueTextAt pide terminar de indexar un @N que una búsqueda de la API dejó a medias.
func (s *Server) enqueueTextAt(ctx context.Context, projectID uuid.UUID, tx uint64) {
	if s.jobs == nil {
		return
	}
	if err := jobs.EnqueueIndexCode(ctx, s.jobs, jobs.IndexCodeArgs{ProjectID: projectID, Tx: tx}); err != nil {
		slog.WarnContext(ctx, "no se pudo pedir el índice de texto de un @N", "tx", tx, "error", err) // idioma: no
	}
}

func (s *Server) enqueueMissingText(ctx context.Context, p store.Project) {
	if s.jobs == nil {
		return
	}
	if err := jobs.EnqueueIndexMissing(ctx, s.q, s.jobs, p); err != nil {
		slog.WarnContext(ctx, "no se pudo pedir el índice de texto", "proyecto", p.Slug, "error", err) // idioma: no
	}
}

// globalCodeResult pasa lo hallado a lo que pinta la página. Todas las líneas de la página caben en textPageBytes, repartidas
// entre los archivos como en la búsqueda de un proyecto.
func globalCodeResult(ctx context.Context, vm vcodigo.GlobalCodeVM, res codesearch.Across, after string) vcodigo.GlobalCodeVM {
	vm.Done = true
	var files []vcodigo.TextFileVM
	for _, h := range res.Hits {
		l := vbase.CodeLinks{Base: "/" + url.PathEscape(h.Org) + "/" + url.PathEscape(h.Project.Slug), Tx: h.Tx}
		for _, fr := range h.Files {
			dir, name := path.Split(fr.Path)
			row := vcodigo.TextFileVM{Path: fr.Path, Dir: dir, Name: name, Href: l.PermaFile(fr.Path), Perma: l.PermaFile(fr.Path),
				Matches: fr.Found.Matches, Capped: fr.Found.Capped, Trimmed: fr.Found.Trimmed, Blocks: fr.Found.Blocks}
			if c, ok := h.Last[fr.LastTx]; ok {
				row.Last = &vbase.LastChange{Tx: c.Tx, Agent: c.Agent, Motive: mensaje.EnIdioma(ctx, textos.MotivoGuardado(ctx, mensaje.Titulo(c.Motive))), At: c.At}
				row.LastHref = vbase.TxHref(l.Base, c.Tx)
			}
			files = append(files, row)
		}
	}
	vm.Short = fitPage(files, textPageBytes)
	inProject := func(t codesearch.Target, tx uint64) string {
		rest, _ := codesearch.SplitRange(vm.Q)
		v := vm.Params(rest)
		v.Set("modo", "texto")
		if tx > 0 {
			v.Set("en", vbase.At(tx))
		}
		return "/" + url.PathEscape(t.Org) + "/" + url.PathEscape(t.Project.Slug) + "/buscar?" + v.Encode()
	}
	for _, h := range res.Hits {
		p := vcodigo.GlobalCodeProjectVM{Name: ui.FullName(h.Org, h.Project.Slug), Href: "/" + url.PathEscape(h.Org) + "/" + url.PathEscape(h.Project.Slug),
			SearchURL: inProject(h.Target, h.Tx), Tx: h.Tx, Note: globalCodeNote(ctx, h)}
		p.Files, files = files[:len(h.Files)], files[len(h.Files):]
		vm.Projects = append(vm.Projects, p)
	}
	for _, x := range res.Unsearched {
		vm.Unsearched = append(vm.Unsearched, vbase.GlobalCodeSkipVM{Name: ui.FullName(x.Org, x.Project.Slug), SearchURL: inProject(x.Target, 0), Why: x.Porque(ctx)})
	}
	vm.Headline = globalCodeHeadline(ctx, res)
	vm.Summary = textos.CodigoBuscaSearchedIn.T(ctx, textos.CodigoBuscaProjects.T(ctx, res.Searched)) + " · " + vcodigo.TextElapsedIn(ctx, res.Elapsed)
	vm.Stopped = globalCodeStopped(ctx, res.Stopped)
	if res.Next != "" {
		v := vm.Params(vm.Q)
		v.Set("desde", res.Next)
		vm.NextURL = "/buscar/codigo?" + v.Encode()
	}
	if after != "" {
		vm.FirstURL = "/buscar/codigo?" + vm.Params(vm.Q).Encode()
	}
	return vm
}

// globalCodeHeadline nunca dice «no hay coincidencias» sin haber mirado todo.
func globalCodeHeadline(ctx context.Context, res codesearch.Across) string {
	all := res.Next == "" && res.Stopped == "" && len(res.Unsearched) == 0
	cut := false
	for _, h := range res.Hits {
		cut = cut || h.Cut || h.Partial
	}
	found := textos.CodigoBuscaFoundIn.T(ctx, vcodigo.CountIn(ctx, textos.CodigoBuscaMatches, res.Lines), textos.CodigoBuscaProjects.T(ctx, len(res.Hits)))
	switch {
	case res.Projects == 0:
		return textos.CodigoBuscaNoProjects.T(ctx)
	case res.Lines == 0 && all && !cut:
		return textos.CodigoBuscaNoResults.T(ctx)
	case res.Lines == 0:
		return textos.CodigoBuscaNoneChecked.T(ctx)
	case !all || cut:
		return "≥ " + found
	}
	return found
}

func globalCodeStopped(ctx context.Context, why string) string {
	switch why {
	case codesearch.StopTime:
		return textos.CodigoBuscaStopTime.T(ctx)
	case codesearch.StopLines:
		return textos.CodigoBuscaStopLines.T(ctx)
	case codesearch.StopBusy:
		return textos.CodigoBuscaStopBusy.T(ctx)
	case codesearch.StopQuota:
		return textos.CodigoBuscaStopQuota.T(ctx)
	}
	return ""
}

func globalCodeNote(ctx context.Context, h codesearch.ProjectHits) string {
	var parts []string
	if h.MoreFiles > 0 {
		parts = append(parts, textos.CodigoBuscaMoreMatching.T(ctx, h.MoreFiles))
	}
	if h.Cut {
		parts = append(parts, textos.CodigoBuscaLineShare.T(ctx))
	}
	if h.Partial {
		parts = append(parts, textos.CodigoBuscaNotWholeChecked.T(ctx))
	}
	return strings.Join(parts, " · ")
}

// globalNamesResult pasa los archivos hallados por nombre a lo que pinta la página.
func globalNamesResult(ctx context.Context, vm vcodigo.GlobalCodeVM, res codesearch.FilesAcross, after string) vcodigo.GlobalCodeVM {
	vm.Done = true
	inProject := func(t codesearch.Target) string {
		rest, _ := codesearch.SplitRange(vm.Q)
		return "/buscar/codigo?" + vm.Params(textos.CodigoBuscaKeyProject.T(ctx)+t.Name()+" "+rest).Encode()
	}
	total := 0
	for _, h := range res.Hits {
		base := "/" + url.PathEscape(h.Org) + "/" + url.PathEscape(h.Project.Slug)
		l := vbase.CodeLinks{Base: base, Tx: h.Tx}
		p := vcodigo.GlobalCodeProjectVM{Name: ui.FullName(h.Org, h.Project.Slug), Href: base, SearchURL: inProject(h.Target), Tx: h.Tx}
		for _, f := range h.Files {
			p.Named = append(p.Named, vcodigo.NamedHit{Path: f.Path, Href: l.PermaFile(f.Path)})
		}
		if h.Total > len(h.Files) {
			p.Note = textos.CodigoBuscaNOfM.T(ctx, strconv.Itoa(len(h.Files)), vcodigo.MilesIn(ctx, h.Total))
		}
		total += h.Total
		vm.Projects = append(vm.Projects, p)
	}
	for _, x := range res.Unsearched {
		vm.Unsearched = append(vm.Unsearched, vbase.GlobalCodeSkipVM{Name: ui.FullName(x.Org, x.Project.Slug), SearchURL: inProject(x.Target), Why: x.Porque(ctx)})
	}
	switch {
	case total > 0:
		vm.Headline = textos.CodigoBuscaFoundIn.T(ctx, vcodigo.CountIn(ctx, textos.CodigoBuscaFiles, total), textos.CodigoBuscaProjects.T(ctx, len(res.Hits)))
	case res.Next == "" && res.Stopped == "" && len(res.Unsearched) == 0:
		vm.Headline = textos.CodigoBuscaNoFileNamed.T(ctx)
	default:
		vm.Headline = textos.CodigoBuscaNoFileChecked.T(ctx)
	}
	vm.Summary = textos.CodigoBuscaCheckedIn.T(ctx, textos.CodigoBuscaProjects.T(ctx, res.Searched))
	vm.Stopped = globalCodeStopped(ctx, res.Stopped)
	if res.Next != "" {
		v := vm.Params(vm.Q)
		v.Set("desde", res.Next)
		vm.NextURL = "/buscar/codigo?" + v.Encode()
	}
	if after != "" {
		vm.FirstURL = "/buscar/codigo?" + vm.Params(vm.Q).Encode()
	}
	return vm
}
