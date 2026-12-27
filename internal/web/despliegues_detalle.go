package web

// GET /{org}/{proj}/despliegues/{id}: un despliegue con lo que le falta y todo lo que le pasó, en orden.

import (
	"errors"
	"net/http"

	"jighub/internal/deployments"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func (s *Server) deploymentPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, p := r.Context(), ref.Project
	who := s.depWho(r, u)
	if !s.deploys.CanView(ctx, who.Actor, p) {
		s.notFound(w, r)
		return
	}
	id, ok := s.deploymentID(w, r)
	if !ok {
		return
	}
	d, err := s.deploys.Get(ctx, p, id)
	var missing *deployments.Error
	if errors.As(err, &missing) && missing.Kind == deployments.KindNotFound {
		s.notFound(w, r)
		return
	} else if err != nil {
		s.depBroken(w, r, err)
		return
	}
	pg, err := s.dbPage(ctx, ref, u, "entornos", textos.EntregaBDespliegueDe.T(ctx, vbase.Txs(d.Tx), d.Environment), vbase.Crumb{Label: textos.BarraEntornos.T(ctx), Href: ref.Base() + "/entornos"},
		vbase.Crumb{Label: d.Environment, Href: ref.Base() + "/entornos/" + d.Environment}, vbase.Crumb{Label: vbase.Txs(d.Tx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	vm := vcodigo.DeploymentPageVM{Page: pg, Base: ref.Base(), D: d}
	if vm.Events, err = s.deploys.Events(ctx, p, id); err != nil {
		s.depBroken(w, r, err)
		return
	}
	list, err := s.deploys.Overview(ctx, p, s.depTip(ctx, p, vm.Page))
	if err != nil {
		s.depBroken(w, r, err)
		return
	}
	for i := range list {
		if list[i].Name != d.Environment {
			continue
		}
		for _, row := range s.envCards(ctx, p, who, list[i:i+1])[0].Open {
			if row.D.ID == id {
				vm.Open = &row
			}
		}
	}
	s.render(w, r, http.StatusOK, vcodigo.DeploymentPageView(vm))
}
