package web

// «Lo que sigues en el código» (internal/pathwatch): las rutas, funciones y líneas de todos los proyectos, para verlas y
// quitarlas. La primera parte de la ruta es «avisos»: en modo cloud ya corre viendo todas las organizaciones (rls.go).

import (
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/pathwatch"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

const myCodePath = "/avisos/vigilados"

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET "+myCodePath, s.acct(s.myCodePage))
		g.HandleFunc("POST "+myCodePath, s.acct(s.myCodeForget))
	})
}

func (s *Server) myCodePage(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	if !s.relWatchGate(w, r, &u) {
		return
	}
	ctx := r.Context()
	failRead := func(err error) {
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.CuentasDatosNoLeerAvisos.T(ctx), textos.CuentasDatosRecargaSegundos.T(ctx))
	}
	items, err := pathwatch.Mine(ctx, s.pool, u.ID)
	if err != nil {
		failRead(err)
		return
	}
	ids := make([]uuid.UUID, len(items))
	for i, x := range items {
		ids[i] = x.Project
	}
	names := map[uuid.UUID]string{}
	if len(ids) > 0 && (!authz.CodeRestricted() || authz.MayReachJigd(ctx, actorOf(&u))) {
		visible, err := s.authz.VisibleAmong(ctx, actorOf(&u), ids)
		if err != nil {
			failRead(err)
			return
		}
		slugs, err := s.q.ListOrgSlugsOfProjects(ctx, ids)
		if err != nil {
			failRead(err)
			return
		}
		orgs := make(map[uuid.UUID]string, len(slugs))
		for _, o := range slugs {
			orgs[o.ID] = o.OrgSlug
		}
		for _, p := range visible {
			names[p.ID] = orgs[p.ID] + "/" + p.Slug
		}
	}
	vm := vcuentas.MyCodeVM{Page: s.pageFor(w, r, u, textos.CuentasDatosLoQueSigues.T(ctx), "avisos", vbase.Crumb{Label: textos.CuentasDatosLoQueSigues.T(ctx)})}
	for _, x := range pathwatch.Named(items, names) {
		row := vcuentas.MyCodeRow{ID: x.ID, Project: x.Name, Path: x.Path, Hidden: x.Hidden}
		switch x.Kind {
		case pathwatch.ItemSymbol:
			row.What = x.Symbol
		case pathwatch.ItemLines:
			row.What = textos.CuentasDatosLineasRango.T(ctx, x.From, x.To)
		}
		if !x.Hidden {
			row.Href = "/" + x.Name + "/avisos-de-ruta"
		}
		vm.Rows = append(vm.Rows, row)
	}
	s.render(w, r, http.StatusOK, vcuentas.MyCodeView(vm))
}

func (s *Server) myCodeForget(w http.ResponseWriter, r *http.Request, u store.User, _ accounts.Caller) {
	if !s.relWatchGate(w, r, &u) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<10)
	_, err := pathwatch.Forget(r.Context(), s.pool, u.ID, r.FormValue("id"))
	s.finish(w, r, myCodePath, err, textos.CuentasDatosYaNoLoSigues.T(r.Context()))
}
