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
	"jighub/internal/jobs"
	"jighub/internal/store"
	"jighub/internal/tope"
	"jighub/internal/web/ui"
)

// `/buscar/codigo`: la búsqueda de texto en el código de todos los proyectos que quien mira puede leer (internal/codesearch,
// global.go; docs/diseno/BUSQUEDA-ENTRE-PROYECTOS.md). Pide sesión. El hueco, la memoria y la cuota son los de la búsqueda de
// texto de un proyecto (globalCodeGate, memoria.go).

// GlobalCodeVM es el dato de la página.
type GlobalCodeVM struct {
	Page
	Q                 string
	Regex, Case, Word bool
	Names             bool // solo nombres de archivo

	Done               bool // se buscó
	ErrReason, ErrHint string

	Headline   string
	Summary    string
	Stopped    string // por qué no se llegó a todos los de esta tanda
	Projects   []GlobalCodeProjectVM
	Unsearched []GlobalCodeSkipVM
	NextURL    string
	FirstURL   string // volver a los primeros, cuando se está siguiendo
	Short      bool
}

// GlobalCodeProjectVM es un proyecto con coincidencias.
type GlobalCodeProjectVM struct {
	Name      string
	Href      string
	SearchURL string // la misma búsqueda en el proyecto, con todas sus coincidencias
	Tx        uint64
	Note      string
	Files     []TextFileVM
	Named     []NamedHit // buscando solo nombres, en vez de Files
}

// GlobalCodeSkipVM es un proyecto que no se miró, y por qué.
type GlobalCodeSkipVM struct{ Name, SearchURL, Why string }

// globalCodeHref es la búsqueda de código en todos los proyectos de un texto.
func globalCodeHref(q string) string {
	if q == "" {
		return "/buscar/codigo"
	}
	return "/buscar/codigo?" + url.Values{"q": {q}}.Encode()
}

// trunkSearchHref es la búsqueda de una consulta con tronco: y proyecto: en la página de ese proyecto; "" si no es de esas.
func trunkSearchHref(vm GlobalCodeVM, q string) string {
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
	v := vm.params(rest)
	v.Del("nombres")
	v.Set("modo", "texto")
	v.Set("tronco", trunk)
	return "/" + url.PathEscape(org) + "/" + url.PathEscape(slug) + "/buscar?" + v.Encode()
}

// params son la consulta y sus opciones, sin desde dónde.
func (vm GlobalCodeVM) params(q string) url.Values {
	v := url.Values{"q": {q}}
	if vm.Regex {
		v.Set("re", "1")
	}
	if vm.Case {
		v.Set("may", "1")
	}
	if vm.Word {
		v.Set("pal", "1")
	}
	if vm.Names {
		v.Set("nombres", "1")
	}
	return v
}

func (s *Server) globalCode(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	q := r.URL.Query()
	after := q.Get("desde")
	vm := GlobalCodeVM{Q: strings.TrimSpace(q.Get("q")), Regex: q.Get("re") == "1", Case: q.Get("may") == "1", Word: q.Get("pal") == "1",
		Names: q.Get("nombres") == "1"}
	vm.Page = s.liteUser(w, r, &u, "inicio", "Buscar código", Crumb{Label: "Buscar", Href: "/buscar"}, Crumb{Label: "Código"})
	if vm.Q == "" {
		s.render(w, r, http.StatusOK, globalCodePage(vm))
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
			vm.ErrReason, vm.ErrHint = query.Reason, query.Hint
		case errors.As(err, &syntax):
			vm.ErrReason, vm.ErrHint = syntax.Reason, syntax.Hint
		case errors.As(err, &unknown):
			vm.ErrReason = "No conozco el lenguaje «" + strings.Join(unknown.Langs, "», «") + "»."
			vm.ErrHint = "Usa su nombre en inglés o la extensión: lenguaje:go, lenguaje:python, lenguaje:ts."
		case errors.Is(err, codesearch.ErrBusy):
			vm.ErrReason, vm.ErrHint = "Hay demasiadas búsquedas a la vez.", "Espera unos segundos y vuelve a intentarlo."
		case errors.Is(err, codesearch.ErrQuota):
			vm.ErrReason, vm.ErrHint = "Has gastado mucho tiempo de búsqueda.", codesearch.QuotaHint(err)
		default:
			s.jigdFail(w, r, err)
			return
		}
		s.render(w, r, limitStatus(w, r, err, http.StatusOK), globalCodePage(vm))
		return
	}
	if vm.Names {
		s.render(w, r, http.StatusOK, globalCodePage(globalNamesResult(vm, named, after)))
		return
	}
	s.indexMissingText(ctx, res)
	s.render(w, r, http.StatusOK, globalCodePage(globalCodeResult(vm, res, after)))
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
		slog.WarnContext(ctx, "no se pudo pedir el índice de texto de un @N", "tx", tx, "error", err)
	}
}

func (s *Server) enqueueMissingText(ctx context.Context, p store.Project) {
	if s.jobs == nil {
		return
	}
	if err := jobs.EnqueueIndexMissing(ctx, s.q, s.jobs, p); err != nil {
		slog.WarnContext(ctx, "no se pudo pedir el índice de texto", "proyecto", p.Slug, "error", err)
	}
}

// globalCodeResult pasa lo hallado a lo que pinta la página. Todas las líneas de la página caben en textPageBytes, repartidas
// entre los archivos como en la búsqueda de un proyecto.
func globalCodeResult(vm GlobalCodeVM, res codesearch.Across, after string) GlobalCodeVM {
	vm.Done = true
	var files []TextFileVM
	for _, h := range res.Hits {
		l := codeLinks{Base: "/" + url.PathEscape(h.Org) + "/" + url.PathEscape(h.Project.Slug), Tx: h.Tx}
		for _, fr := range h.Files {
			dir, name := path.Split(fr.Path)
			row := TextFileVM{Path: fr.Path, Dir: dir, Name: name, Href: l.PermaFile(fr.Path), Perma: l.PermaFile(fr.Path),
				Matches: fr.Found.Matches, Capped: fr.Found.Capped, Trimmed: fr.Found.Trimmed, Blocks: fr.Found.Blocks}
			if c, ok := h.Last[fr.LastTx]; ok {
				row.Last = &LastChange{Tx: c.Tx, Agent: c.Agent, Motive: c.Motive, At: c.At}
				row.LastHref = txHref(l.Base, c.Tx)
			}
			files = append(files, row)
		}
	}
	vm.Short = fitPage(files, textPageBytes)
	inProject := func(t codesearch.Target, tx uint64) string {
		rest, _ := codesearch.SplitRange(vm.Q)
		v := vm.params(rest)
		v.Set("modo", "texto")
		if tx > 0 {
			v.Set("en", at(tx))
		}
		return "/" + url.PathEscape(t.Org) + "/" + url.PathEscape(t.Project.Slug) + "/buscar?" + v.Encode()
	}
	for _, h := range res.Hits {
		p := GlobalCodeProjectVM{Name: ui.FullName(h.Org, h.Project.Slug), Href: "/" + url.PathEscape(h.Org) + "/" + url.PathEscape(h.Project.Slug),
			SearchURL: inProject(h.Target, h.Tx), Tx: h.Tx, Note: globalCodeNote(h)}
		p.Files, files = files[:len(h.Files)], files[len(h.Files):]
		vm.Projects = append(vm.Projects, p)
	}
	for _, x := range res.Unsearched {
		vm.Unsearched = append(vm.Unsearched, GlobalCodeSkipVM{Name: ui.FullName(x.Org, x.Project.Slug), SearchURL: inProject(x.Target, 0), Why: x.Why})
	}
	vm.Headline = globalCodeHeadline(res)
	vm.Summary = "Se buscó en " + plural(res.Searched, "proyecto", "proyectos") + " · " + textElapsed(res.Elapsed)
	vm.Stopped = globalCodeStopped(res.Stopped)
	if res.Next != "" {
		v := vm.params(vm.Q)
		v.Set("desde", res.Next)
		vm.NextURL = "/buscar/codigo?" + v.Encode()
	}
	if after != "" {
		vm.FirstURL = "/buscar/codigo?" + vm.params(vm.Q).Encode()
	}
	return vm
}

// globalCodeHeadline nunca dice «no hay coincidencias» sin haber mirado todo.
func globalCodeHeadline(res codesearch.Across) string {
	all := res.Next == "" && res.Stopped == "" && len(res.Unsearched) == 0
	cut := false
	for _, h := range res.Hits {
		cut = cut || h.Cut || h.Partial
	}
	found := milesEs(res.Lines) + " " + pluralWord(res.Lines, "coincidencia", "coincidencias") + " en " + plural(len(res.Hits), "proyecto", "proyectos")
	switch {
	case res.Projects == 0:
		return "No hay proyectos donde buscar con esa consulta"
	case res.Lines == 0 && all && !cut:
		return "Sin coincidencias"
	case res.Lines == 0:
		return "Sin coincidencias en lo que se miró"
	case !all || cut:
		return "≥ " + found
	}
	return found
}

func globalCodeStopped(why string) string {
	switch why {
	case codesearch.StopTime:
		return "Se acabó el tiempo de esta búsqueda antes de llegar a todos los proyectos."
	case codesearch.StopLines:
		return "Se llegó al tope de líneas antes de llegar a todos los proyectos."
	case codesearch.StopBusy:
		return "El servidor está ocupado y no se llegó a todos los proyectos."
	case codesearch.StopQuota:
		return "Gastaste tu tiempo de búsqueda de este minuto y no se llegó a todos los proyectos."
	}
	return ""
}

func globalCodeNote(h codesearch.ProjectHits) string {
	var parts []string
	if h.MoreFiles > 0 {
		parts = append(parts, plural(h.MoreFiles, "archivo más", "archivos más")+" con coincidencias")
	}
	if h.Cut {
		parts = append(parts, "se dejó de buscar al llegar a su parte de las líneas")
	}
	if h.Partial {
		parts = append(parts, "no se miró entero")
	}
	return strings.Join(parts, " · ")
}

// globalNamesResult pasa los archivos hallados por nombre a lo que pinta la página.
func globalNamesResult(vm GlobalCodeVM, res codesearch.FilesAcross, after string) GlobalCodeVM {
	vm.Done = true
	inProject := func(t codesearch.Target) string {
		rest, _ := codesearch.SplitRange(vm.Q)
		return "/buscar/codigo?" + vm.params("proyecto:"+t.Name()+" "+rest).Encode()
	}
	total := 0
	for _, h := range res.Hits {
		base := "/" + url.PathEscape(h.Org) + "/" + url.PathEscape(h.Project.Slug)
		l := codeLinks{Base: base, Tx: h.Tx}
		p := GlobalCodeProjectVM{Name: ui.FullName(h.Org, h.Project.Slug), Href: base, SearchURL: inProject(h.Target), Tx: h.Tx}
		for _, f := range h.Files {
			p.Named = append(p.Named, NamedHit{Path: f.Path, Href: l.PermaFile(f.Path)})
		}
		if h.Total > len(h.Files) {
			p.Note = strconv.Itoa(len(h.Files)) + " de " + milesEs(h.Total)
		}
		total += h.Total
		vm.Projects = append(vm.Projects, p)
	}
	for _, x := range res.Unsearched {
		vm.Unsearched = append(vm.Unsearched, GlobalCodeSkipVM{Name: ui.FullName(x.Org, x.Project.Slug), SearchURL: inProject(x.Target), Why: x.Why})
	}
	switch {
	case total > 0:
		vm.Headline = milesEs(total) + " " + pluralWord(total, "archivo", "archivos") + " en " + plural(len(res.Hits), "proyecto", "proyectos")
	case res.Next == "" && res.Stopped == "" && len(res.Unsearched) == 0:
		vm.Headline = "Ningún archivo se llama así"
	default:
		vm.Headline = "Ningún archivo en lo que se miró"
	}
	vm.Summary = "Se miró en " + plural(res.Searched, "proyecto", "proyectos")
	vm.Stopped = globalCodeStopped(res.Stopped)
	if res.Next != "" {
		v := vm.params(vm.Q)
		v.Set("desde", res.Next)
		vm.NextURL = "/buscar/codigo?" + v.Encode()
	}
	if after != "" {
		vm.FirstURL = "/buscar/codigo?" + vm.params(vm.Q).Encode()
	}
	return vm
}
