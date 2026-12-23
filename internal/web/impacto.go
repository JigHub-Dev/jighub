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
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

var impactLabels = map[string]string{usos.TouchRemoved: "quitada", usos.TouchMoved: "movida", usos.TouchSignature: "cambia de firma", usos.TouchBody: "cambiada por dentro"}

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
	ref := vbase.ProjectRef{Org: org, Project: p}
	in := usos.ImpactQuery{Project: p, Range: codesearch.Range{After: q.Get("desde")}}
	vm := vcodigo.SymImpactVM{Project: ui.FullName(org.Slug, p.Slug), Base: ref.Base()}
	key, n := "", uint64(0)
	switch {
	case q.Get("cambio") != "" && q.Get("propuesta") == "":
		tx, ok := parseJump(q.Get("cambio"))
		if !ok || tx == 0 {
			s.fail(w, r, http.StatusBadRequest, "Eso no es un @N", "Escribe el número de un cambio, por ejemplo @35.")
			return
		}
		in.Change, key, n = tx, "cambio", tx
		vm.What, vm.BackHref = vbase.Txs(tx), vbase.TxHref(ref.Base(), tx)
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
		vm.Page = s.liteUser(w, r, &u, "inicio", "Quién usa fuera lo que toca "+vm.What, vbase.Crumb{Label: vm.Project, Href: ref.Base()}, vbase.Crumb{Label: vm.What, Href: vm.BackHref}, vbase.Crumb{Label: "Usos fuera"})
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
			vm.URL = vcodigo.ImpactURL(ref.Base(), key, n)
		}
		s.render(w, r, http.StatusOK, vcodigo.SymImpactPanel(vm))
		return
	}
	s.render(w, r, http.StatusOK, vcodigo.SymImpactPage(vm))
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

// symImpactResult pasa lo hallado a lo que se pinta.
func symImpactResult(vm vcodigo.SymImpactVM, res usos.Impact) vcodigo.SymImpactVM {
	vm.Note = res.Note
	if vm.Note != "" {
		return vm
	}
	before := vbase.CodeLinks{Base: vm.Base, Tx: res.Base}
	used := 0
	for _, x := range res.Symbols {
		name := x.Name
		if x.Scope != "" {
			name = x.Scope + "." + name
		}
		row := vcodigo.SymImpactRow{Name: name, Kind: x.Kind, KindLabel: symKindLabel(x.Kind), What: impactLabels[x.What],
			Where: x.Path + ":" + strconv.Itoa(x.Line), Href: before.PermaFile(x.Path) + "#L" + strconv.Itoa(x.Line),
			Sig: x.Sig, NewSig: x.NewSig, MovedTo: x.MovedTo}
		if len(x.Projects) > 0 {
			used++
			row.Projects = symUsesResult(vbase.SymUsesVM{Name: x.Name, Base: vm.Base}, usos.Result{Projects: x.Projects}, "").Projects
		}
		vm.Symbols = append(vm.Symbols, row)
	}
	var left []string
	if res.Over > 0 {
		left = append(left, vbase.Plural(res.Over, "definición tocada más que no se buscó", "definiciones tocadas más que no se buscaron"))
	}
	if res.Omitted > 0 {
		left = append(left, vbase.Plural(res.Omitted, "archivo del cambio sin comparar", "archivos del cambio sin comparar"))
	}
	vm.Left = strings.Join(left, " · ")
	for _, x := range res.Unsearched {
		vm.Unsearched = append(vm.Unsearched, vbase.GlobalCodeSkipVM{Name: ui.FullName(x.Org, x.Slug),
			SearchURL: "/" + url.PathEscape(x.Org) + "/" + url.PathEscape(x.Slug), Why: x.Why})
	}
	// «Nadie» solo se afirma si se miró todo.
	switch {
	case used > 0:
		vm.Headline = "Se usan fuera " + strconv.Itoa(used) + " de " + vbase.Plural(len(res.Symbols), "definición tocada", "definiciones tocadas") + " (" + vbase.Plural(res.Searched, "proyecto mirado", "proyectos mirados") + ")"
	case res.Next == "" && res.Stopped == "" && len(res.Unsearched) == 0 && vm.Left == "":
		vm.Headline = "Ningún otro proyecto a tu alcance importa lo que toca (" + vbase.Plural(res.Searched, "proyecto mirado", "proyectos mirados") + ")"
	default:
		vm.Headline = "Sin usos fuera en lo que se miró (" + vbase.Plural(res.Searched, "proyecto", "proyectos") + ")"
	}
	switch res.Stopped {
	case usos.StopTime:
		vm.Stopped = "Se acabó el tiempo de esta búsqueda antes de llegar a todos los proyectos."
	case usos.StopFiles:
		vm.Stopped = "Se leyó el máximo de archivos antes de llegar a todos los proyectos."
	}
	return vm
}
