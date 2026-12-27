package web

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

// «Depende de #N» (internal/proposals/depende.go): el panel de la columna lateral y sus dos formularios.

// loadPropDependencies pone en la vista de qué depende y cuáles la esperan.
func (s *Server) loadPropDependencies(ctx context.Context, pr proposals.Proposal, vm *vbase.PropVM) (err error) {
	vm.Deps, err = s.props.Dependencies(ctx, pr)
	return err
}

// propDepend es POST …/propuestas/{n}/depende (add) y …/depende/quitar. Quién puede lo decide el servicio.
func (s *Server) propDepend(add bool) func(http.ResponseWriter, *http.Request, vbase.ProjectRef, store.User) {
	return func(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
		pr, ok := s.propLoad(w, r, ref)
		if !ok {
			return
		}
		on, err := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(r.FormValue("de")), "#"))
		if err != nil || on < 1 {
			s.propPage(w, r, ref, &u, pr, "resumen", textos.RevisionPropuestasDiElNumero.T(r.Context()), statusRejected)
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
func dependencyWhy(ctx context.Context, unmet []proposals.Dependency) string {
	names := make([]string, len(unmet))
	for i, d := range unmet {
		switch d.State {
		case proposals.StateClosed:
			return textos.RevisionPropuestasDependeCerrada.T(ctx, strconv.Itoa(d.Number))
		case proposals.StateReverted:
			return textos.RevisionPropuestasDependeRevertida.T(ctx, strconv.Itoa(d.Number))
		}
		names[i] = "#" + strconv.Itoa(d.Number)
	}
	return textos.RevisionPropuestasPrimeroTieneQueEntrar.T(ctx, strings.Join(names, ", "))
}
