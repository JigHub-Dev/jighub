package web

// Dependencias del proyecto (internal/deps, docs/diseno/DEPENDENCIAS.md): la lista y el SBOM los ve quien lee el código; los
// avisos de fallos, quien puede entrar cambios; descartarlos, quien mantiene.

import (
	"context"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func (s *Server) routesDeps(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/dependencias", s.project(s.depsPage))
	p.HandleFunc("GET /{org}/{proj}/dependencias/sbom", s.project(s.depsSBOM))
	p.HandleFunc("GET /{org}/{proj}/dependencias/revision", s.project(s.depsReviewPage)) // deps_revision.go
	p.HandleFunc("GET /{org}/{proj}/dependencias/dependientes", s.project(s.depsDependentsPage))
	p.HandleFunc("POST /{org}/{proj}/dependencias/{id}/descartar", s.project(s.writer(authz.ProjectSettings, s.depsDismiss)))
	p.HandleFunc("POST /{org}/{proj}/dependencias/{id}/reabrir", s.project(s.writer(authz.ProjectSettings, s.depsReopen)))
}

func (s *Server) depsAllowed(ctx context.Context, u *store.User, ref vbase.ProjectRef) (alerts, triage bool) {
	if u == nil || !s.can(ctx, u, authz.ProjectLand, ref) {
		return false, false
	}
	return true, s.can(ctx, u, authz.ProjectSettings, ref)
}

// depsRoom aparta la memoria de una pantalla o un SBOM. ok false: ya contestó.
func (s *Server) depsRoom(w http.ResponseWriter, r *http.Request) (*http.Request, func(), bool) {
	held, release, err := tope.Heavy.Reserve(r.Context(), capped(vcodigo.DepsMemory))
	if err != nil {
		var mem *tope.MemoryError
		if errors.As(err, &mem) {
			mem.SetHeader(w.Header())
			s.fail(w, r, mem.Status(), textos.CodigoAnalisisNoAbrirDeps.T(r.Context()), mem.UserMessage())
		}
		return r, nil, false
	}
	return r.WithContext(held), release, true
}

func (s *Server) depsPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	r, release, ok := s.depsRoom(w, r)
	if !ok {
		return
	}
	defer release()
	ctx := r.Context()
	pg, err := s.dbPage(ctx, ref, u, "dependencias", textos.CodigoAnalisisDependencias.T(ctx), vbase.Crumb{Label: textos.CodigoAnalisisDependencias.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	vm, err := s.depsVM(ctx, ref, u, r.URL.Query())
	if err != nil {
		slog.ErrorContext(ctx, "dependencias: no se pudieron leer", "proyecto", ref.Project.Slug, "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.CodigoAnalisisNoLeerDeps.T(r.Context()), textos.CodigoAnalisisFalloLectura.T(r.Context()))
		return
	}
	vm.Page = pg
	s.render(w, r, http.StatusOK, vcodigo.DepsPageView(vm))
}

func (s *Server) depsVM(ctx context.Context, ref vbase.ProjectRef, u *store.User, q url.Values) (vcodigo.DepsVM, error) {
	vm := vcodigo.DepsVM{OSVOff: !s.cfg.OSV, Query: strings.TrimSpace(q.Get("q")), Ecosystem: q.Get("ecosistema"), License: q.Get("licencia"), File: q.Get("archivo"), Focus: q.Get("paquete")}
	vm.CanAlerts, vm.CanTriage = s.depsAllowed(ctx, u, ref)
	var err error
	if vm.State, err = s.deps.Status(ctx, ref.Project); err != nil {
		return vm, err
	}
	all, err := s.deps.Packages(ctx, ref.Project)
	if err != nil {
		return vm, err
	}
	if vm.CanAlerts {
		alerts, err := s.deps.AlertsOf(ctx, ref.Project, all)
		if err != nil {
			return vm, err
		}
		for _, a := range alerts {
			switch a.State() {
			case deps.Open:
				vm.Open = append(vm.Open, a)
			case deps.Dismissed:
				vm.Dismissed = append(vm.Dismissed, a)
			default:
				vm.Resolved++
			}
		}
	}
	name := strings.ToLower(vm.Query)
	var chains deps.Chains
	for _, p := range all {
		if vm.Focus != "" && p.Ref() == vm.Focus {
			if chains == nil {
				chains = deps.NewChains(all)
			}
			vm.Detail = append(vm.Detail, vcodigo.DepsFocus{Package: p, Chain: chains.To(p.Path, vm.Focus)})
		}
	}
	// Dónde se declara cada uno: los manifiestos se leen ahora. Si jig no contesta, la página sale sin ese dato.
	var declared []deps.Declared
	if s.jd != nil {
		if declared, vm.Partial, err = s.deps.Manifests(rls.WithOrg(ctx, ref.Project.OrgID), s.fijas(ref.Project), ref.Project); err != nil {
			slog.WarnContext(ctx, "dependencias: no se pudieron leer los manifiestos", "proyecto", ref.Project.Slug, "error", err)
			declared, vm.Partial = nil, true
		}
	}
	joined := deps.Join(all, declared)
	ecosystems, files, licenses := map[string]bool{}, map[string]bool{}, map[string]bool{}
	var list []deps.Listed
	for _, p := range joined {
		ecosystems[p.Ecosystem], files[p.Path] = true, true
		if p.License != "" {
			licenses[p.License] = true
		}
		for _, d := range p.Declared {
			files[d.Manifest] = true
		}
		if (vm.File == "" || p.DeclaredIn(vm.File)) && (vm.Ecosystem == "" || p.Ecosystem == vm.Ecosystem) &&
			(name == "" || strings.Contains(strings.ToLower(p.Name), name)) &&
			(vm.License == "" || p.License == vm.License || vm.License == "-" && p.License == "") {
			list = append(list, p)
		}
	}
	vm.Ecosystems, vm.Files = slices.Sorted(maps.Keys(ecosystems)), slices.Sorted(maps.Keys(files))
	vm.Licenses = slices.Sorted(maps.Keys(licenses))
	// Primero lo que consta que es directo: es lo que se puede subir a mano.
	slices.SortStableFunc(list, func(a, b deps.Listed) int {
		switch {
		case deps.Yes(a.Direct) == deps.Yes(b.Direct):
			return 0
		case deps.Yes(a.Direct):
			return -1
		}
		return 1
	})
	vm.Found = len(list)
	vm.Pages = max((len(list)+vcodigo.DepsPerPage-1)/vcodigo.DepsPerPage, 1)
	n, _ := strconv.Atoi(q.Get("pag"))
	vm.Number = min(max(n, 1), vm.Pages)
	from := (vm.Number - 1) * vcodigo.DepsPerPage
	vm.Rows = list[from:min(from+vcodigo.DepsPerPage, len(list))]
	return vm, nil
}

func (s *Server) depsDismiss(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	s.depsTriage(w, r, ref, "deps-descarte", func(ctx context.Context, id uuid.UUID) error {
		return s.deps.Dismiss(ctx, ref.Project, id, actorOf(&u), r.FormValue("motivo"), clientIP(r))
	})
}

func (s *Server) depsReopen(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	s.depsTriage(w, r, ref, "deps-reabierto", func(ctx context.Context, id uuid.UUID) error {
		return s.deps.Reopen(ctx, ref.Project, id, actorOf(&u), clientIP(r))
	})
}

func (s *Server) depsTriage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, done string, do func(context.Context, uuid.UUID) error) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	code := done
	switch err := do(r.Context(), id); {
	case err == nil:
	case errors.Is(err, deps.ErrReason):
		code = "deps-motivo"
	case errors.Is(err, deps.ErrState), errors.Is(err, deps.ErrNotFound):
		code = "deps-estado"
	default:
		slog.ErrorContext(r.Context(), "dependencias: no se pudo cambiar el aviso", "proyecto", ref.Project.Slug, "error", err)
		code = "no-guardado"
	}
	s.setFlash(w, code)
	http.Redirect(w, r, ref.Base()+"/dependencias", http.StatusSeeOther)
}
