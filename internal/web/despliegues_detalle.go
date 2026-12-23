package web

// GET /{org}/{proj}/despliegues/{id}: un despliegue con lo que le falta y todo lo que le pasó, en orden.

import (
	"errors"
	"net/http"

	"jighub/internal/deployments"
	"jighub/internal/store"
)

// DeploymentPageVM es la página de un despliegue.
type DeploymentPageVM struct {
	Page
	Base   string
	D      deployments.Deployment
	Open   *DeployRow // si sigue abierto, con lo que quien mira puede hacer
	Events []deployments.Event
}

func (s *Server) deploymentPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
	pg, err := s.dbPage(ctx, ref, u, "entornos", "Despliegue de "+txs(d.Tx)+" en "+d.Environment, Crumb{Label: "Entornos", Href: ref.Base() + "/entornos"},
		Crumb{Label: d.Environment, Href: ref.Base() + "/entornos/" + d.Environment}, Crumb{Label: txs(d.Tx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	vm := DeploymentPageVM{Page: pg, Base: ref.Base(), D: d}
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
	s.render(w, r, http.StatusOK, deploymentPageView(vm))
}
