package web

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/codesearch"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/tope"
	"jighub/internal/usos"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// `/buscar/usos`: quién usa una función o un tipo desde los demás proyectos que quien mira puede leer (internal/usos,
// docs/diseno/SIMBOLOS.md). Pide sesión. El hueco, la memoria y la cuota son los de una búsqueda de texto. Con `parcial=1` es
// el fragmento del panel de símbolos; sin él, la página entera (también sin JavaScript).

// symUsesURL es la dirección de los usos de una definición en otros proyectos ("" si su lenguaje no se analiza).
func symUsesURL(ref vbase.ProjectRef, name, file string, line int) string {
	if !usos.Analyzes(file) {
		return ""
	}
	return "/buscar/usos?" + url.Values{"proyecto": {ref.Org.Slug + "/" + ref.Project.Slug}, "nombre": {name}, "ruta": {file},
		"linea": {strconv.Itoa(line)}}.Encode()
}

// withUses pone en cada fila el enlace a sus usos en otros proyectos. Pide sesión: sin ella no se ofrece.
func withUses(rows []vcodigo.SymRow, ref vbase.ProjectRef, u *store.User) []vcodigo.SymRow {
	if u == nil {
		return rows
	}
	for i := range rows {
		rows[i].UsesURL = symUsesURL(ref, rows[i].Name, rows[i].Path, rows[i].Line)
	}
	return rows
}

// usesGate es globalCodeGate para /buscar/usos: gasta lo mismo que una búsqueda de texto.
func (s *Server) usesGate(next http.Handler) http.HandlerFunc {
	heavy := s.heavy(fixed(searchMemory), next)
	return func(w http.ResponseWriter, r *http.Request) {
		if _, _, anon := tope.Who(r.Context()); anon || r.URL.Query().Get("nombre") == "" {
			next.ServeHTTP(w, r)
			return
		}
		accountSearch(w, r, next, heavy)
	}
}

func (s *Server) symbolUses(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	q := r.URL.Query()
	name := q.Get("nombre")
	orgSlug, slug, _ := strings.Cut(q.Get("proyecto"), "/")
	if !symbols.ValidName(name) {
		s.fail(w, r, http.StatusBadRequest, "Ese nombre no es un identificador", "Los símbolos son nombres de programa: letras, dígitos y guion bajo.")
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
	ref := vbase.ProjectRef{Org: org, Project: p}
	vm := vbase.SymUsesVM{Partial: q.Get("parcial") == "1", Name: name, Project: ui.FullName(org.Slug, p.Slug), Base: ref.Base(),
		TextURL: "/buscar/codigo?" + url.Values{"q": {name}, "pal": {"1"}}.Encode()}
	vm.Page = s.liteUser(w, r, &u, "inicio", "Usos de "+name, vbase.Crumb{Label: vm.Project, Href: ref.Base()}, vbase.Crumb{Label: "Usos de " + name})
	file, ferr := cleanPath(q.Get("ruta"))
	if ferr != nil {
		s.notFound(w, r)
		return
	}
	line, _ := strconv.Atoi(q.Get("linea"))
	after := q.Get("desde")
	res, err := usos.Search{Authz: s.authz, Q: s.q, DB: s.pool, JD: s.jd}.Find(ctx, actorOf(&u),
		usos.Query{Project: p, Name: name, Path: file, Line: line, Range: codesearch.Range{After: after}})
	codesearch.Leave(ctx) // ya no busca: quien lea despacio la página no retiene el hueco
	tope.Heavy.Yield(ctx, searchPageMemory)
	var many *usos.AmbiguousError
	switch {
	case errors.Is(err, usos.ErrNoDefinition):
		vm.Err = "En la punta del tronco no hay una definición de «" + name + "» ahí."
	case errors.As(err, &many):
		for _, d := range many.Defs[:min(len(many.Defs), 20)] {
			vm.Choices = append(vm.Choices, vbase.SymUsesChoice{Where: d.Path + ":" + strconv.Itoa(d.Line), Href: symUsesURL(ref, name, d.Path, d.Line)})
		}
	case errors.Is(err, codesearch.ErrBusy):
		vm.Err = "Hay demasiadas búsquedas a la vez. Espera unos segundos y vuelve a intentarlo."
	case errors.Is(err, codesearch.ErrQuota):
		vm.Err = "Has gastado mucho tiempo de búsqueda. Espera un minuto."
	case err != nil:
		s.jigdFail(w, r, err)
		return
	default:
		vm = symUsesResult(vm, res, after)
		for _, x := range res.Index {
			s.enqueueSymbols(ctx, x.ID, x.Tx)
		}
	}
	if vm.Partial {
		s.render(w, r, http.StatusOK, vbase.SymUsesBody(vm))
		return
	}
	s.render(w, r, http.StatusOK, vbase.SymUsesPage(vm))
}

// symUsesResult pasa lo hallado a lo que se pinta.
func symUsesResult(vm vbase.SymUsesVM, res usos.Result, after string) vbase.SymUsesVM {
	if res.Path != "" {
		vm.Def = res.Path + ":" + strconv.Itoa(res.Line)
		vm.DefHref = vbase.CodeLinks{Base: vm.Base, Tx: res.Tx}.PermaFile(res.Path) + "#L" + strconv.Itoa(res.Line)
	}
	vm.Package, vm.Note = res.Package, res.Note
	if vm.Note != "" {
		return vm
	}
	clean := res.Next == "" && res.Stopped == "" && len(res.Unsearched) == 0
	for _, p := range res.Projects {
		base := "/" + url.PathEscape(p.Org) + "/" + url.PathEscape(p.Slug)
		l := vbase.CodeLinks{Base: base, Tx: p.Tx}
		pv := vbase.SymUsesProjectVM{Name: ui.FullName(p.Org, p.Slug), Href: base, Tx: p.Tx}
		var notes []string
		if p.More > 0 {
			notes = append(notes, vbase.Plural(p.More, "archivo más", "archivos más")+" con usos")
		}
		if p.Partial {
			notes = append(notes, "no se miraron todos sus archivos")
		}
		if p.Pending > 0 {
			notes = append(notes, vbase.Plural(p.Pending, "archivo aún sin indexar", "archivos aún sin indexar"))
		}
		clean = clean && !p.Partial && p.Pending == 0
		pv.Note = strings.Join(notes, " · ")
		for _, f := range p.Files {
			fv := vbase.SymUsesFileVM{Path: f.Path, Href: l.PermaFile(f.Path), Sure: f.Certainty == usos.Sure, Why: strings.Join(f.Why, "; "), Count: f.Count}
			occ := func(list []usos.Line) []vbase.SymOccVM {
				var out []vbase.SymOccVM
				for _, x := range list {
					out = append(out, vbase.SymOccVM{Line: x.Line, Text: x.Text, Href: fv.Href + "#L" + strconv.Itoa(x.Line)})
				}
				return out
			}
			fv.Imports, fv.Lines = occ(f.Imports), occ(f.Lines)
			pv.Files = append(pv.Files, fv)
		}
		vm.Projects = append(vm.Projects, pv)
	}
	for _, x := range res.Unsearched {
		vm.Unsearched = append(vm.Unsearched, vbase.GlobalCodeSkipVM{Name: ui.FullName(x.Org, x.Slug),
			SearchURL: "/" + url.PathEscape(x.Org) + "/" + url.PathEscape(x.Slug) + "/simbolos?q=" + url.QueryEscape(vm.Name), Why: x.Why})
	}
	// «Ninguno» solo se afirma si se miró todo.
	switch {
	case len(res.Projects) > 0:
		vm.Headline = "Lo usan " + vbase.Plural(len(res.Projects), "proyecto", "proyectos") + " de " + vbase.Plural(res.Searched, "mirado", "mirados")
	case clean:
		vm.Headline = "Ningún otro proyecto lo importa (" + vbase.Plural(res.Searched, "proyecto mirado", "proyectos mirados") + ")"
	default:
		vm.Headline = "Sin usos en lo que se miró (" + vbase.Plural(res.Searched, "proyecto", "proyectos") + ")"
	}
	switch res.Stopped {
	case usos.StopTime:
		vm.Stopped = "Se acabó el tiempo de esta búsqueda antes de llegar a todos los proyectos."
	case usos.StopFiles:
		vm.Stopped = "Se leyó el máximo de archivos antes de llegar a todos los proyectos."
	}
	base := url.Values{"proyecto": {strings.TrimPrefix(vm.Base, "/")}, "nombre": {vm.Name}, "ruta": {res.Path}, "linea": {strconv.Itoa(res.Line)}}
	if after != "" {
		vm.FirstURL = "/buscar/usos?" + base.Encode()
	}
	if res.Next != "" {
		base.Set("desde", res.Next)
		vm.NextURL = "/buscar/usos?" + base.Encode()
	}
	return vm
}
