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
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/tope"
)

const (
	depsMemory  = 48 << 20 // los paquetes de un proyecto en el tope, más la página o el SBOM
	depsPerPage = 100
	// Cuántos avisos y cuántas referencias se pintan; el resto sale por la API.
	depsShownAlerts = 200
	depsShownRefs   = 30
)

func (s *Server) routesDeps(p *http.ServeMux) {
	p.HandleFunc("GET /{org}/{proj}/dependencias", s.project(s.depsPage))
	p.HandleFunc("GET /{org}/{proj}/dependencias/sbom", s.project(s.depsSBOM))
	p.HandleFunc("GET /{org}/{proj}/dependencias/revision", s.project(s.depsReviewPage)) // deps_revision.go
	p.HandleFunc("GET /{org}/{proj}/dependencias/dependientes", s.project(s.depsDependentsPage))
	p.HandleFunc("POST /{org}/{proj}/dependencias/{id}/descartar", s.project(s.writer(authz.ProjectSettings, s.depsDismiss)))
	p.HandleFunc("POST /{org}/{proj}/dependencias/{id}/reabrir", s.project(s.writer(authz.ProjectSettings, s.depsReopen)))
}

// DepsVM es el dato de la pantalla de dependencias.
type DepsVM struct {
	Page
	State     deps.Status
	CanAlerts bool // puede entrar cambios: ve los avisos
	CanTriage bool // mantiene: los descarta y reabre
	OSVOff    bool // las descargas de la base están apagadas en esta instalación

	Open      []deps.Alert
	Dismissed []deps.Alert
	Resolved  int

	Query     string // filtro por nombre
	Ecosystem string // filtro
	License   string // filtro: la licencia exacta, o «-» para los que no la dicen
	File      string // filtro por archivo de bloqueo o manifiesto
	Focus     string // «nombre@versión» del que se quiere saber quién depende
	Rows      []deps.Listed
	Found     int // paquetes que cumplen el filtro
	// Lo que hay para elegir en los filtros, y si quedó algún manifiesto sin leer.
	Ecosystems []string
	Files      []string
	Licenses   []string // las que escriben los archivos; vacía: ninguno dice licencias
	Partial    bool
	Number     int // página, desde 1
	Pages      int
	Detail     []DepsFocus
}

// DepsFocus es un paquete concreto en un archivo: por qué está y qué arrastra.
type DepsFocus struct {
	Package deps.Package
	Chain   []string // desde una dependencia directa hasta él
}

// Link arma la dirección de la página con los filtros puestos y los que se cambian.
func (vm DepsVM) Link(changes ...string) string {
	v := url.Values{}
	for k, val := range map[string]string{"q": vm.Query, "ecosistema": vm.Ecosystem, "licencia": vm.License, "archivo": vm.File, "paquete": vm.Focus} {
		if val != "" {
			v.Set(k, val)
		}
	}
	for i := 0; i+1 < len(changes); i += 2 {
		if changes[i+1] == "" {
			v.Del(changes[i])
		} else {
			v.Set(changes[i], changes[i+1])
		}
	}
	out := vm.Proj.Base() + "/dependencias"
	if len(v) > 0 {
		out += "?" + v.Encode()
	}
	return out
}

// FocusLink pide quién depende de un paquete y baja hasta la respuesta, que queda debajo de los avisos.
func (vm DepsVM) FocusLink(ref string) string {
	return vm.Link("paquete", ref, "pag", "") + "#deps-detalle"
}

// BaseDate es la descarga más vieja de la base entre los ecosistemas que tiene.
func (vm DepsVM) BaseDate() time.Time {
	var out time.Time
	for _, at := range vm.State.Database {
		if out.IsZero() || at.Before(out) {
			out = at
		}
	}
	return out
}

func depsSeverity(s string) (kind, label string) {
	label = deps.SeverityName(s)
	switch s {
	case "critical", "high":
		return "peligro", label
	case "medium":
		return "aviso", label
	case "low":
		return "info", label
	}
	return "neutro", label
}

// depsChain escribe una cadena de «nombre@versión» con flechas.
func depsChain(chain []string) string { return strings.Join(chain, " → ") }

func depsTx(tx uint64) string { return strconv.FormatUint(tx, 10) }

func depsHead[T any](list []T, n int) []T { return list[:min(n, len(list))] }

// depsTags dice solo lo que el formato aclara: nada de «indirecta» ni «de producción» por omisión.
func depsTags(direct, dev *bool) string {
	var tags []string
	switch {
	case deps.Yes(direct):
		tags = append(tags, "directa")
	case deps.No(direct):
		tags = append(tags, "indirecta")
	}
	if deps.Yes(dev) {
		tags = append(tags, "desarrollo")
	}
	return strings.Join(tags, ", ")
}

// depsNote es lo que hay que saber de un archivo: por qué no se leyó o qué no dice.
func depsNote(f deps.LockFile) string {
	if f.Error != "" {
		if f.Packages > 0 {
			return f.Error + " Se muestra la última lectura buena."
		}
		return f.Error
	}
	var notes []string
	if f.Truncated {
		notes = append(notes, "Recortado por los topes: faltan paquetes o relaciones.")
	}
	if !f.KnowsDirect {
		notes = append(notes, "No dice cuáles son directas.")
	}
	if !f.KnowsDev {
		notes = append(notes, "No marca las de desarrollo.")
	}
	return strings.Join(notes, " ")
}

func (s *Server) depsAllowed(ctx context.Context, u *store.User, ref ProjectRef) (alerts, triage bool) {
	if u == nil || !s.can(ctx, u, authz.ProjectLand, ref) {
		return false, false
	}
	return true, s.can(ctx, u, authz.ProjectSettings, ref)
}

// depsRoom aparta la memoria de una pantalla o un SBOM. ok false: ya contestó.
func (s *Server) depsRoom(w http.ResponseWriter, r *http.Request) (*http.Request, func(), bool) {
	held, release, err := tope.Heavy.Reserve(r.Context(), capped(depsMemory))
	if err != nil {
		var mem *tope.MemoryError
		if errors.As(err, &mem) {
			mem.SetHeader(w.Header())
			s.fail(w, r, mem.Status(), "No pudimos abrir las dependencias", mem.UserMessage())
		}
		return r, nil, false
	}
	return r.WithContext(held), release, true
}

func (s *Server) depsPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	r, release, ok := s.depsRoom(w, r)
	if !ok {
		return
	}
	defer release()
	ctx := r.Context()
	pg, err := s.dbPage(ctx, ref, u, "dependencias", "Dependencias", Crumb{Label: "Dependencias"})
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las dependencias", "Falló la lectura de la base de datos. Vuelve a cargar en unos segundos.")
		return
	}
	vm.Page = pg
	s.render(w, r, http.StatusOK, depsPageView(vm))
}

func (s *Server) depsVM(ctx context.Context, ref ProjectRef, u *store.User, q url.Values) (DepsVM, error) {
	vm := DepsVM{OSVOff: !s.cfg.OSV, Query: strings.TrimSpace(q.Get("q")), Ecosystem: q.Get("ecosistema"), License: q.Get("licencia"), File: q.Get("archivo"), Focus: q.Get("paquete")}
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
			vm.Detail = append(vm.Detail, DepsFocus{Package: p, Chain: chains.To(p.Path, vm.Focus)})
		}
	}
	// Dónde se declara cada uno: los manifiestos se leen ahora. Si jig no contesta, la página sale sin ese dato.
	var declared []deps.Declared
	if s.jd != nil {
		if declared, vm.Partial, err = s.deps.Manifests(rls.WithOrg(ctx, ref.Project.OrgID), s.jd, ref.Project); err != nil {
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
	vm.Pages = max((len(list)+depsPerPage-1)/depsPerPage, 1)
	n, _ := strconv.Atoi(q.Get("pag"))
	vm.Number = min(max(n, 1), vm.Pages)
	from := (vm.Number - 1) * depsPerPage
	vm.Rows = list[from:min(from+depsPerPage, len(list))]
	return vm, nil
}

func (s *Server) depsDismiss(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	s.depsTriage(w, r, ref, "deps-descarte", func(ctx context.Context, id uuid.UUID) error {
		return s.deps.Dismiss(ctx, ref.Project, id, actorOf(&u), r.FormValue("motivo"), clientIP(r))
	})
}

func (s *Server) depsReopen(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	s.depsTriage(w, r, ref, "deps-reabierto", func(ctx context.Context, id uuid.UUID) error {
		return s.deps.Reopen(ctx, ref.Project, id, actorOf(&u), clientIP(r))
	})
}

func (s *Server) depsTriage(w http.ResponseWriter, r *http.Request, ref ProjectRef, done string, do func(context.Context, uuid.UUID) error) {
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
