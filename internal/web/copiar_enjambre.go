package web

// Ajustes → Copiar ajustes del enjambre: traer a este proyecto la cola, las preguntas y las alertas de atasco de otro. Se
// elige, se ve qué cambia (lo de ahora y lo nuevo) y se aplica. Las reglas y los permisos están en internal/copiarajustes
// (docs/diseno/copiar-ajustes.md, «El enjambre»).

import (
	"net/http"
	"slices"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/copiarajustes"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		const b = "/{org}/{proj}/ajustes/copiar-enjambre"
		p.HandleFunc("GET "+b, s.project(s.swarmCopyPage))
		p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectSettings, s.swarmCopyRun)))
	})
}

// SwarmCopyVM es la pantalla.
type SwarmCopyVM struct {
	PS      ProjectSettingsVM
	Sources []CopyChoice
	Kinds   []CopyChoice
	Report  *copiarajustes.Report // nil: todavía no se pidió nada; si no, con un solo resultado
	Problem string
}

// swarmCopyVM arma el formulario. ok=false: ya respondió.
func (s *Server) swarmCopyVM(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User, from string, kinds []copiarajustes.Kind) (SwarmCopyVM, accounts.Caller, bool) {
	base, c, ok := s.settingsBase(w, r, ref, u, "copiar-enjambre", "Copiar ajustes del enjambre")
	if !ok {
		return SwarmCopyVM{}, c, false
	}
	sources, err := s.copier().SwarmSources(r.Context(), c, ref.Org, ref.Project)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los proyectos", "No se cambió nada. Vuelve a cargar la página.")
		return SwarmCopyVM{}, c, false
	}
	vm := SwarmCopyVM{PS: base}
	for _, p := range sources {
		vm.Sources = append(vm.Sources, CopyChoice{Value: p.Slug, Label: p.Name + " (" + p.Slug + ")", Checked: p.Slug == from})
	}
	for _, k := range copiarajustes.SwarmKinds {
		vm.Kinds = append(vm.Kinds, CopyChoice{Value: string(k), Label: k.Name(), Checked: slices.Contains(kinds, k)})
	}
	return vm, c, true
}

func (s *Server) swarmCopyPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if vm, _, ok := s.swarmCopyVM(w, r, ref, u, r.URL.Query().Get("origen"), copiarajustes.SwarmKinds); ok {
		s.render(w, r, http.StatusOK, swarmCopyView(vm))
	}
}

func (s *Server) swarmCopyRun(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	if !personHere(r, u) {
		s.fail(w, r, http.StatusForbidden, "Los ajustes del enjambre los copia una persona", "Ni los agentes ni los tokens los editan.")
		return
	}
	if !s.formOrFail(w, r) {
		return
	}
	from := formVal(r, "origen")
	var kinds []copiarajustes.Kind
	for _, k := range r.PostForm["que"] {
		kinds = append(kinds, copiarajustes.Kind(k))
	}
	vm, c, ok := s.swarmCopyVM(w, r, ref, &u, from, kinds)
	if !ok {
		return
	}
	rep, err := s.copier().Pull(r.Context(), c, ref.Org, ref.Project.Slug, from, kinds, r.PostFormValue("aplicar") == "si")
	status := http.StatusOK
	switch {
	case err == nil:
		vm.Report = &rep
	case isUserFacing(err):
		vm.Problem, status = err.Error(), accounts.HTTPStatus(err)
	default:
		s.logErr(r, err)
		vm.Problem, status = "No pudimos leer los ajustes. No se cambió nada: vuelve a intentarlo.", http.StatusInternalServerError
	}
	s.render(w, r, status, swarmCopyView(vm))
}
