package web

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/antesdesubir"
	"jighub/internal/deployments"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// Qué sale en una subida (/{org}/{proj}/entornos/{name}/subida): por omisión, de lo que tiene el entorno a la punta; con
// ?desde= y ?hasta=, entre dos @N; con ?despliegue=, lo que cambió aquel despliegue. Solo para quien ve los despliegues.

func (s *Server) envShip(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, p := r.Context(), ref.Project
	name := r.PathValue("name")
	if !s.deploys.CanView(ctx, s.depWho(r, u).Actor, p) {
		s.notFound(w, r)
		return
	}
	pg, err := s.dbPage(ctx, ref, u, "entornos", textos.EntregaBQueSaleEn.T(ctx, name), vbase.Crumb{Label: textos.BarraEntornos.T(ctx), Href: ref.Base() + "/entornos"},
		vbase.Crumb{Label: name, Href: ref.Base() + "/entornos/" + name}, vbase.Crumb{Label: textos.EntregaBQueSale.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := vcodigo.EnvShipVM{Page: pg, Base: ref.Base(), Env: name}
	tip := s.depTip(ctx, p, vm.Page)
	list, err := s.deploys.Overview(ctx, p, tip)
	if err != nil {
		s.depBroken(w, r, err)
		return
	}
	var env *deployments.EnvStatus
	for i := range list {
		if list[i].Name == name {
			env = &list[i]
		}
	}
	if env == nil {
		s.notFound(w, r)
		return
	}
	vm.Prev, vm.PrevTx = env.Previous, env.PreviousTx
	var from, to uint64
	if env.Current != nil {
		from = env.Current.Tx
	}
	to = tip
	q := r.URL.Query()
	past := false // se mira un despliegue ya hecho
	if raw := q.Get("despliegue"); raw != "" {
		id, err := uuid.Parse(raw)
		if err != nil {
			s.notFound(w, r)
			return
		}
		d, err := s.deploys.Get(ctx, p, id)
		if err != nil || d.EnvironmentID() != env.ID {
			s.notFound(w, r)
			return
		}
		if from, err = s.deploys.Before(ctx, p, d); err != nil {
			s.depBroken(w, r, err)
			return
		}
		to, past = d.Tx, d.State == deployments.StateOK
	} else {
		ok := true
		if raw := strings.TrimSpace(q.Get("desde")); raw != "" {
			from, ok = parseShipTx(raw)
		}
		if raw := strings.TrimSpace(q.Get("hasta")); ok && raw != "" {
			to, ok = parseShipTx(raw)
		}
		if !ok {
			vm.Alert = textos.EntregaBDosPuntos.T(ctx)
			vm.FromText, vm.ToText = q.Get("desde"), q.Get("hasta")
			s.render(w, r, http.StatusBadRequest, vcodigo.EnvShipView(vm))
			return
		}
	}
	vm.FromText, vm.ToText = vbase.Txs(from), vbase.Txs(to)
	status := http.StatusOK
	switch {
	case from > tip || to > tip:
		vm.Alert, status = textos.EntregaBTroncoVa.T(ctx, vbase.Txs(tip)), http.StatusBadRequest
	case to == 0:
		vm.Alert = textos.EntregaBNadaQueSubir.T(ctx)
	case from == to:
		vm.Alert = textos.EntregaBMismoPunto.T(ctx, vbase.Txs(to))
	default:
		lo, hi := from, to
		if from > to {
			lo, hi, vm.Back = to, from, true
		}
		sum, err := s.rels.Summarize(ctx, p, convProject(ref), lo, hi)
		if err != nil {
			s.depBroken(w, r, err)
			return
		}
		s.titleSummary(ctx, p.ID, sum)
		if vm.Sh, err = s.deploys.Shipment(ctx, p, sum); err != nil {
			s.depBroken(w, r, err)
			return
		}
		var motives []*string
		for _, l := range [][]deployments.Change{vm.Sh.Dropped, vm.Sh.Removed, vm.Sh.Restored} {
			for i := range l {
				motives = append(motives, &l[i].Motive)
			}
		}
		s.titleMotives(ctx, p.ID, motives...)
		heading := func(in context.Context) string {
			switch {
			case vm.Back:
				return textos.EntregaBQueSeRetira.T(in, name, vbase.Txs(from), vbase.Txs(to))
			case past:
				return textos.EntregaBQueSubioA.T(in, name)
			}
			return textos.EntregaBQueSaleEn.T(in, name)
		}
		vm.Heading = heading(ctx)
		listed := 0
		for _, g := range vm.Sh.Summary.Tasks {
			listed += len(g.Items)
		}
		if vm.Sh.Summary.Truncated {
			vm.Others = max(vm.Sh.Summary.Total-listed, 0)
		}
		vm.Ready = true
		var jig antesdesubir.Jig
		if s.jd != nil { // un *jigd.Client nil dentro de la interfaz no es nil
			jig = s.jd
		}
		vm.Before = antesdesubir.Look(ctx, jig, p.JigdProject, vm.Sh.From, vm.Sh.To, vm.Sh.Summary.Tasks)
		vm.Text = vm.Sh.TextIn(ctx, heading(ctx)) + vm.Before.Markdown(vm.Back) // lo de antes de subir va todavía en español
		if !past && !vm.Back && pg.Status != nil && pg.Status.VerifyOn {
			if green := max(pg.Status.Green, pg.Status.GreenFull); to > green {
				vm.Warning = textos.EntregaBSinVerificar.T(ctx, vbase.Txs(to))
				if green > 0 {
					vm.Warning += " " + textos.EntregaBUltimoVerificado.T(ctx, vbase.Txs(green))
				}
			} else if change, revert, err := s.deploys.Broken(ctx, p, to); err != nil {
				s.logErr(r, err)
			} else if change != 0 {
				vm.Warning = textos.EntregaBTodaviaIncluye.T(ctx, vbase.Txs(to), vbase.Txs(change), vbase.Txs(revert))
			}
		}
	}
	s.render(w, r, status, vcodigo.EnvShipView(vm))
}

// parseShipTx admite @0, que es «desde el principio».
func parseShipTx(raw string) (uint64, bool) {
	n, err := strconv.ParseUint(strings.TrimPrefix(raw, "@"), 10, 63)
	return n, err == nil
}
