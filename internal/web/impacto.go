package web

// «Quién lo usa fuera» de un @N o de una propuesta (docs/diseno/SIMBOLOS.md): las definiciones públicas que quita, mueve o
// cambia y quién las usa en los demás proyectos que se pueden ver. La búsqueda es la de internal/usos; el hueco, la memoria y
// la cuota, los de una búsqueda. Solo con sesión.

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"jighub/internal/codesearch"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/symbols"
	"jighub/internal/tope"
	"jighub/internal/usos"
	"jighub/internal/web/ui"
)

// SymImpactVM es el dato de la página.
type SymImpactVM struct {
	Page
	Project    string
	Base       string
	What       string // «@12» o «la propuesta #3»
	BackHref   string
	Note       string // por qué no se buscó
	Err        string
	Headline   string
	Symbols    []SymImpactRow
	Left       string // lo del cambio que no se llegó a mirar
	Unsearched []GlobalCodeSkipVM
	Stopped    string
	NextURL    string
	FirstURL   string
	// URL y Version son del panel de la página de la propuesta (parte=panel): la página entera de esta búsqueda y la versión mirada.
	URL     string
	Version int
}

// SymImpactRow es una definición tocada.
type SymImpactRow struct {
	Name      string
	Kind      string
	KindLabel string
	What      string
	Where     string // ruta:línea antes del cambio
	Href      string
	Sig       string
	NewSig    string
	MovedTo   string
	Projects  []SymUsesProjectVM
}

var impactLabels = map[string]string{usos.TouchRemoved: "quitada", usos.TouchMoved: "movida", usos.TouchSignature: "cambia de firma", usos.TouchBody: "cambiada por dentro"}

// impactURL es la página de afectados fuera de un @N (clave «cambio») o de una propuesta («propuesta»).
func impactURL(projectBase, key string, n uint64) string {
	return "/buscar/afectados?" + url.Values{"proyecto": {strings.TrimPrefix(projectBase, "/")}, key: {strconv.FormatUint(n, 10)}}.Encode()
}

// impactGate es usesGate para /buscar/afectados.
func (s *Server) impactGate(next http.Handler) http.HandlerFunc {
	heavy := s.heavy(fixed(searchMemory), next)
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if _, _, anon := tope.Who(r.Context()); anon || q.Get("cambio") == "" && q.Get("propuesta") == "" {
			next.ServeHTTP(w, r)
			return
		}
		accountSearch(w, r, next, heavy)
	}
}

func (s *Server) symbolImpact(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	q := r.URL.Query()
	orgSlug, slug, _ := strings.Cut(q.Get("proyecto"), "/")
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
	ref := ProjectRef{Org: org, Project: p}
	in := usos.ImpactQuery{Project: p, Range: codesearch.Range{After: q.Get("desde")}}
	vm := SymImpactVM{Project: ui.FullName(org.Slug, p.Slug), Base: ref.Base()}
	key, n := "", uint64(0)
	switch {
	case q.Get("cambio") != "" && q.Get("propuesta") == "":
		tx, ok := parseJump(q.Get("cambio"))
		if !ok || tx == 0 {
			s.fail(w, r, http.StatusBadRequest, "Eso no es un @N", "Escribe el número de un cambio, por ejemplo @35.")
			return
		}
		in.Change, key, n = tx, "cambio", tx
		vm.What, vm.BackHref = txs(tx), txHref(ref.Base(), tx)
	case q.Get("propuesta") != "" && q.Get("cambio") == "" && s.props != nil:
		number, err := strconv.Atoi(q.Get("propuesta"))
		if err != nil || number < 1 {
			s.notFound(w, r)
			return
		}
		key, n = "propuesta", uint64(number)
		vm.What, vm.BackHref = "la propuesta #"+strconv.Itoa(number), ref.Base()+"/propuestas/"+strconv.Itoa(number)
	default:
		s.notFound(w, r)
		return
	}
	// El panel de la propuesta pide solo el trozo: sin armar la página, que se llevaría el aviso pendiente.
	panel := key == "propuesta" && q.Get("parte") == "panel" && r.Header.Get("HX-Request") == "true"
	if !panel {
		vm.Page = s.liteUser(w, r, &u, "inicio", "Quién usa fuera lo que toca "+vm.What, Crumb{Label: vm.Project, Href: ref.Base()}, Crumb{Label: vm.What, Href: vm.BackHref}, Crumb{Label: "Usos fuera"})
	}
	if key == "propuesta" {
		if in, vm.Version, err = s.impactProposal(ctx, in, int(n)); errors.Is(err, proposals.ErrNotFound) {
			s.notFound(w, r)
			return
		} else if err != nil {
			s.jigdFail(w, r, err)
			return
		}
	}
	res, err := usos.Search{Authz: s.authz, Q: s.q, DB: s.pool, JD: s.jd}.Impact(ctx, actorOf(&u), in)
	codesearch.Leave(ctx) // ya no busca: quien lea despacio la página no retiene el hueco
	tope.Heavy.Yield(ctx, searchPageMemory)
	switch {
	case errors.Is(err, usos.ErrNoChange):
		vm.Err = "Ese @N no está en el índice del proyecto."
	case errors.Is(err, codesearch.ErrBusy):
		vm.Err = "Hay demasiadas búsquedas a la vez. Espera unos segundos y vuelve a intentarlo."
	case errors.Is(err, codesearch.ErrQuota):
		vm.Err = "Has gastado mucho tiempo de búsqueda. Espera un minuto."
	case err != nil:
		s.jigdFail(w, r, err)
		return
	default:
		vm = symImpactResult(vm, res)
		base := url.Values{"proyecto": {org.Slug + "/" + p.Slug}, key: {strconv.FormatUint(n, 10)}}
		if in.Range.After != "" {
			vm.FirstURL = "/buscar/afectados?" + base.Encode()
		}
		vm.URL = "/buscar/afectados?" + base.Encode()
		if res.Next != "" {
			base.Set("desde", res.Next)
			vm.NextURL = "/buscar/afectados?" + base.Encode()
		}
		for _, x := range res.Index {
			s.enqueueSymbols(ctx, x.ID, x.Tx)
		}
	}
	if panel {
		if vm.URL == "" {
			vm.URL = impactURL(ref.Base(), key, n)
		}
		s.render(w, r, http.StatusOK, symImpactPanel(vm))
		return
	}
	s.render(w, r, http.StatusOK, symImpactPage(vm))
}

// impactProposal pone en la consulta los archivos de una propuesta, antes y después, y dice de qué versión son.
func (s *Server) impactProposal(ctx context.Context, in usos.ImpactQuery, number int) (usos.ImpactQuery, int, error) {
	pr, err := s.props.Get(ctx, in.Project, number)
	if err != nil {
		return in, 0, err
	}
	base, sides, omitted, err := s.props.Sides(ctx, in.Project, pr, func(p string) bool { return symbols.LangOf(p) != "" },
		usos.MaxEditedFiles, symbols.MaxBytes, usos.MaxEditedBytes)
	if err != nil {
		return in, 0, err
	}
	in.Base, in.Omitted = base, omitted
	for _, x := range sides {
		in.Files = append(in.Files, usos.Edited{Path: x.Path, Old: x.Before, New: x.After})
	}
	return in, pr.Rev, nil
}

// impactPanelFiles dice de un proyecto cuántos archivos lo usan y si alguno es seguro.
func impactPanelFiles(p SymUsesProjectVM) string {
	certainty := "posible"
	for _, f := range p.Files {
		if f.Sure {
			certainty = "seguro"
		}
	}
	return plural(len(p.Files), "archivo", "archivos") + ", " + certainty
}

// impactPanelSkipped nombra los proyectos (todos legibles) que no se miraron enteros.
func impactPanelSkipped(list []GlobalCodeSkipVM) string {
	names := make([]string, len(list))
	for i, x := range list {
		names[i] = x.Name
	}
	return strings.Join(names, ", ")
}

// symImpactResult pasa lo hallado a lo que se pinta.
func symImpactResult(vm SymImpactVM, res usos.Impact) SymImpactVM {
	vm.Note = res.Note
	if vm.Note != "" {
		return vm
	}
	before := codeLinks{Base: vm.Base, Tx: res.Base}
	used := 0
	for _, x := range res.Symbols {
		name := x.Name
		if x.Scope != "" {
			name = x.Scope + "." + name
		}
		row := SymImpactRow{Name: name, Kind: x.Kind, KindLabel: symKindLabel(x.Kind), What: impactLabels[x.What],
			Where: x.Path + ":" + strconv.Itoa(x.Line), Href: before.PermaFile(x.Path) + "#L" + strconv.Itoa(x.Line),
			Sig: x.Sig, NewSig: x.NewSig, MovedTo: x.MovedTo}
		if len(x.Projects) > 0 {
			used++
			row.Projects = symUsesResult(SymUsesVM{Name: x.Name, Base: vm.Base}, usos.Result{Projects: x.Projects}, "").Projects
		}
		vm.Symbols = append(vm.Symbols, row)
	}
	var left []string
	if res.Over > 0 {
		left = append(left, plural(res.Over, "definición tocada más que no se buscó", "definiciones tocadas más que no se buscaron"))
	}
	if res.Omitted > 0 {
		left = append(left, plural(res.Omitted, "archivo del cambio sin comparar", "archivos del cambio sin comparar"))
	}
	vm.Left = strings.Join(left, " · ")
	for _, x := range res.Unsearched {
		vm.Unsearched = append(vm.Unsearched, GlobalCodeSkipVM{Name: ui.FullName(x.Org, x.Slug),
			SearchURL: "/" + url.PathEscape(x.Org) + "/" + url.PathEscape(x.Slug), Why: x.Why})
	}
	// «Nadie» solo se afirma si se miró todo.
	switch {
	case used > 0:
		vm.Headline = "Se usan fuera " + strconv.Itoa(used) + " de " + plural(len(res.Symbols), "definición tocada", "definiciones tocadas") + " (" + plural(res.Searched, "proyecto mirado", "proyectos mirados") + ")"
	case res.Next == "" && res.Stopped == "" && len(res.Unsearched) == 0 && vm.Left == "":
		vm.Headline = "Ningún otro proyecto a tu alcance importa lo que toca (" + plural(res.Searched, "proyecto mirado", "proyectos mirados") + ")"
	default:
		vm.Headline = "Sin usos fuera en lo que se miró (" + plural(res.Searched, "proyecto", "proyectos") + ")"
	}
	switch res.Stopped {
	case usos.StopTime:
		vm.Stopped = "Se acabó el tiempo de esta búsqueda antes de llegar a todos los proyectos."
	case usos.StopFiles:
		vm.Stopped = "Se leyó el máximo de archivos antes de llegar a todos los proyectos."
	}
	return vm
}
