package web

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/codesearch"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/usos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// `/buscar/definicion`: la definición, en otro proyecto que quien mira puede leer, de un nombre que un archivo importa
// (internal/usos, docs/diseno/SIMBOLOS.md). Pide sesión y gasta como una búsqueda. Con `parcial=1` es el trozo del panel de
// símbolos; sin él, la página entera (también sin JavaScript).

// symDefOutURL es la dirección de la definición fuera de un nombre escrito en un archivo ("" si su lenguaje no se analiza).
func symDefOutURL(ref vbase.ProjectRef, name, file string, line int, tx uint64) string {
	if !usos.Analyzes(file) {
		return ""
	}
	q := url.Values{"proyecto": {ref.Org.Slug + "/" + ref.Project.Slug}, "nombre": {name}, "ruta": {file}}
	if line > 0 {
		q.Set("linea", strconv.Itoa(line))
	}
	if tx > 0 {
		q.Set("en", vbase.At(tx))
	}
	return "/buscar/definicion?" + q.Encode()
}

// externalNames son los nombres de un archivo que vienen de fuera del proyecto. Sin sesión no hay ninguno: la búsqueda en
// otros proyectos la pide. Cada versión de un archivo se mira una vez.
func (s *Server) externalNames(ctx context.Context, p store.Project, path string, tx uint64, data []byte) []string {
	if _, _, anon := tope.Who(ctx); anon {
		return nil
	}
	names, err := memo(s.cache, "symfuera:"+s.llave(ctx, p)+":"+strconv.FormatUint(tx, 10)+":"+path, 10*time.Minute, func() ([]string, error) {
		return usos.External(path, string(data)), nil
	})
	if err != nil {
		return nil
	}
	return names
}

// importedFromOutside dice si el archivo en @tx trae name de fuera: entonces el panel busca su definición en otros proyectos.
func (s *Server) importedFromOutside(ctx context.Context, p store.Project, tx uint64, path, name string) bool {
	if path == "" || symbols.LangOf(path) == "" || !s.ensurePaths(ctx, p, tx) {
		return false
	}
	info, err := s.catMemo(ctx, p, tx, path)
	if err != nil || info.Size > symbols.MaxBytes {
		return false
	}
	data, _, err := s.readMemo(ctx, p, tx, path, symbols.MaxBytes, info.Hash, info.Size)
	if err != nil {
		return false
	}
	_, found := slices.BinarySearch(s.externalNames(ctx, p, path, tx, data), name)
	return found
}

func (s *Server) symbolDefinitionOut(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	q := r.URL.Query()
	name := q.Get("nombre")
	orgSlug, slug, _ := strings.Cut(q.Get("proyecto"), "/")
	if !symbols.ValidName(name) {
		s.fail(w, r, http.StatusBadRequest, textos.CodigoBuscaNotIdentifier.T(ctx), textos.CodigoBuscaSymbolsAre.T(ctx))
		return
	}
	org, err := s.q.GetOrgBySlug(ctx, orgSlug)
	if err != nil {
		s.notFound(w, r)
		return
	}
	if s.strongAuthWall(w, r, org, actorOf(&u)) {
		return
	}
	p, err := s.q.GetProject(ctx, store.GetProjectParams{OrgID: org.ID, Slug: slug})
	if err != nil || !s.canView(ctx, p, &u) {
		s.notFound(w, r) // lo privado responde como lo que no existe
		return
	}
	file, ferr := cleanPath(q.Get("ruta"))
	if ferr != nil || file == "" {
		s.notFound(w, r)
		return
	}
	var tx uint64
	if raw := strings.TrimSpace(q.Get("en")); raw != "" {
		n, ok := parseJump(raw)
		if !ok {
			s.fail(w, r, http.StatusBadRequest, textos.CodigoBuscaNotAnN.T(ctx), textos.CodigoBuscaTypeChange.T(ctx))
			return
		}
		tx = n
	}
	line, _ := strconv.Atoi(q.Get("linea"))
	after := q.Get("desde")
	ref := vbase.ProjectRef{Org: org, Project: p}
	vm := vcodigo.SymDefOutVM{Partial: q.Get("parcial") == "1", Name: name, Project: ui.FullName(org.Slug, p.Slug), Base: ref.Base(),
		TextURL: "/buscar/codigo?" + url.Values{"q": {name}, "pal": {"1"}}.Encode()}
	vm.Page = s.liteUser(w, r, &u, "inicio", textos.CodigoBuscaDefinitionOf.T(ctx, name), vbase.Crumb{Label: vm.Project, Href: ref.Base()}, vbase.Crumb{Label: textos.CodigoBuscaDefinitionOf.T(ctx, name)})
	res, err := usos.Search{Authz: s.authz, Q: s.q, DB: s.pool, JD: s.jd}.Definitions(ctx, actorOf(&u),
		usos.DefQuery{Project: p, Name: name, Path: file, Line: line, Tx: tx, Range: codesearch.Range{After: after}})
	codesearch.Leave(ctx) // ya no busca: quien lea despacio la página no retiene el hueco
	tope.Heavy.Yield(ctx, searchPageMemory)
	switch {
	case errors.Is(err, usos.ErrNoFile):
		vm.Err = textos.CodigoBuscaNoSuchFile.T(ctx)
	case errors.Is(err, codesearch.ErrBusy):
		vm.Err = textos.CodigoBuscaBusyHead.T(ctx) + " " + textos.CodigoBuscaWaitRetry.T(ctx)
	case errors.Is(err, codesearch.ErrQuota):
		vm.Err = textos.CodigoBuscaSpentHead.T(ctx) + " " + textos.CodigoBuscaWaitMinute.T(ctx)
	case err != nil:
		s.jigdFail(w, r, err)
		return
	default:
		vm = s.symDefOutResult(ctx, ref, vm, res, after)
		for _, x := range res.Index {
			s.enqueueSymbols(ctx, x.ID, x.Tx)
		}
	}
	if vm.Partial {
		s.render(w, r, http.StatusOK, vcodigo.SymDefOutBody(vm))
		return
	}
	s.render(w, r, http.StatusOK, vcodigo.SymDefOutPage(vm))
}

// symDefOutResult pasa lo hallado a lo que se pinta.
func (s *Server) symDefOutResult(ctx context.Context, ref vbase.ProjectRef, vm vcodigo.SymDefOutVM, res usos.Definitions, after string) vcodigo.SymDefOutVM {
	from := vbase.CodeLinks{Base: vm.Base, Tx: res.Tx}.PermaFile(res.Path)
	vm.From, vm.FromHref = res.Path, from
	if res.Line > 0 {
		vm.From += ":" + strconv.Itoa(res.Line)
		vm.FromHref += "#L" + strconv.Itoa(res.Line)
	}
	vm.Note = res.NoteIn(ctx)
	if vm.Note != "" {
		return vm
	}
	for _, d := range res.Found {
		base := "/" + url.PathEscape(d.Org) + "/" + url.PathEscape(d.Slug)
		l := vbase.CodeLinks{Base: base, Tx: d.Tx}
		row := vcodigo.SymDefOutRow{Project: ui.FullName(d.Org, d.Slug), Href: l.PermaFile(d.Def.Path) + "#L" + strconv.Itoa(d.Def.Line),
			Path: d.Def.Path, Line: d.Def.Line, Kind: d.Def.Kind, KindLabel: symKindLabelIn(ctx, d.Def.Kind), Scope: d.Def.Scope, Sig: d.Def.Sig,
			Package: d.Package, Sure: d.Certainty == usos.Sure, Why: strings.Join(d.Reasons(ctx), "; "),
			UsesURL:  "/buscar/usos?" + url.Values{"proyecto": {d.Org + "/" + d.Slug}, "nombre": {d.Def.Name}, "ruta": {d.Def.Path}, "linea": {strconv.Itoa(d.Def.Line)}}.Encode(),
			LocalURL: base + "/simbolos?q=" + url.QueryEscape(d.Def.Name)}
		for _, x := range d.Imports {
			row.Imports = append(row.Imports, vbase.SymOccVM{Line: x.Line, Text: x.Text, Href: from + "#L" + strconv.Itoa(x.Line)})
		}
		if c := d.Change; c != nil {
			row.Change = &vcodigo.SymWhy{Tx: c.Tx, Href: vbase.TxHref(base, c.Tx), Agent: c.Agent, Human: c.Human, Motive: c.Motive, At: c.At, WholeFile: c.WholeFile}
			s.titleMotives(rls.WithOrg(ctx, d.OrgID), d.ID, &row.Change.Motive)
			s.signWhy(rls.WithOrg(ctx, d.OrgID), d.ID, row.Change)
		}
		vm.Found = append(vm.Found, row)
	}
	for _, x := range res.Unsearched {
		vm.Unsearched = append(vm.Unsearched, vbase.GlobalCodeSkipVM{Name: ui.FullName(x.Org, x.Slug),
			SearchURL: "/" + url.PathEscape(x.Org) + "/" + url.PathEscape(x.Slug) + "/simbolos?q=" + url.QueryEscape(vm.Name), Why: x.WhyIn(ctx)})
	}
	// «Ninguno» solo se afirma si se miró todo.
	switch {
	case len(res.Found) > 0:
		vm.Headline = textos.CodigoBuscaDefsImported.T(ctx, len(res.Found))
	case res.Next == "" && res.Stopped == "" && len(res.Unsearched) == 0:
		vm.Headline = textos.CodigoBuscaNoneDefines.T(ctx, textos.CodigoBuscaProjectsChecked.T(ctx, res.Searched))
	default:
		vm.Headline = textos.CodigoBuscaNotFoundChecked.T(ctx, textos.CodigoBuscaProjects.T(ctx, res.Searched))
	}
	switch res.Stopped {
	case usos.StopTime:
		vm.Stopped = textos.CodigoBuscaStopTime.T(ctx)
	case usos.StopFiles:
		vm.Stopped = textos.CodigoBuscaStopFiles.T(ctx)
	}
	line := ""
	if res.Line > 0 {
		line = strconv.Itoa(res.Line)
	}
	base := url.Values{"proyecto": {ref.Org.Slug + "/" + ref.Project.Slug}, "nombre": {vm.Name}, "ruta": {res.Path}, "linea": {line}, "en": {vbase.At(res.Tx)}}
	if after != "" {
		vm.FirstURL = "/buscar/definicion?" + base.Encode()
	}
	if res.Next != "" {
		base.Set("desde", res.Next)
		vm.NextURL = "/buscar/definicion?" + base.Encode()
	}
	return vm
}
