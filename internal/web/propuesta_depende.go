package web

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/proposals"
	"jighub/internal/store"
)

// «Depende de #N» (internal/proposals/depende.go): el panel de la columna lateral y sus dos formularios.

// loadPropDependencies pone en la vista de qué depende y cuáles la esperan.
func (s *Server) loadPropDependencies(ctx context.Context, pr proposals.Proposal, vm *PropVM) (err error) {
	vm.Deps, err = s.props.Dependencies(ctx, pr)
	return err
}

// propDepend es POST …/propuestas/{n}/depende (add) y …/depende/quitar. Quién puede lo decide el servicio.
func (s *Server) propDepend(add bool) func(http.ResponseWriter, *http.Request, ProjectRef, store.User) {
	return func(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
		pr, ok := s.propLoad(w, r, ref)
		if !ok {
			return
		}
		on, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(r.FormValue("de")), "#"))
		if err != nil || on < 1 {
			s.propPage(w, r, ref, &u, pr, "resumen", "Di el número de la propuesta de la que depende.", statusRejected)
			return
		}
		code := "prop-depende"
		if add {
			err = s.props.AddDependency(r.Context(), ref.Project, u, pr.Number, on)
		} else {
			code = "prop-no-depende"
			err = s.props.RemoveDependency(r.Context(), ref.Project, u, pr.Number, on)
		}
		if err != nil {
			s.propActionFail(w, r, ref, u, pr, err)
			return
		}
		s.setFlash(w, code)
		http.Redirect(w, r, ref.Base()+"/propuestas/"+strconv.Itoa(pr.Number)+"#depende", http.StatusSeeOther)
	}
}

// dependencyWhy es por qué «Unir» sale apagado.
func dependencyWhy(unmet []proposals.Dependency) string {
	names := make([]string, len(unmet))
	for i, d := range unmet {
		switch d.State {
		case proposals.StateClosed:
			return "Depende de #" + strconv.Itoa(d.Number) + ", que se cerró sin entrar: reábrela o quita la dependencia."
		case proposals.StateReverted:
			return "Depende de #" + strconv.Itoa(d.Number) + ", que entró y se revirtió: vuelve a meter lo suyo o quita la dependencia."
		}
		names[i] = "#" + strconv.Itoa(d.Number)
	}
	return "Depende de " + strings.Join(names, ", ") + ": primero tiene que entrar."
}

func dependencyState(state string) string {
	switch state {
	case proposals.StateMerged:
		return "ya entró"
	case proposals.StateClosed:
		return "cerrada sin unir"
	case proposals.StateDraft:
		return "borrador"
	case proposals.StateReverted:
		return "entró y se revirtió"
	}
	return "abierta"
}
