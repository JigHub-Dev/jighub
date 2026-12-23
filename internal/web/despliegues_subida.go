package web

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/deployments"
	"jighub/internal/store"
)

// Qué sale en una subida (/{org}/{proj}/entornos/{name}/subida): por omisión, de lo que tiene el entorno a la punta; con
// ?desde= y ?hasta=, entre dos @N; con ?despliegue=, lo que cambió aquel despliegue. Solo para quien ve los despliegues.

// EnvShipVM es la página de una subida.
type EnvShipVM struct {
	Page
	Base, Env        string
	FromText, ToText string // lo que queda escrito en el formulario
	Back             bool   // va de un @N nuevo a uno más viejo: lo que se cuenta es lo que se retira
	Heading          string
	Sh               deployments.Shipment
	Text             string
	Others           int // cambios que cuentan pero no se listan
	Prev             string
	PrevTx           uint64
	Alert            string
	Warning          string // lo que sube no está verificado
	Ready            bool   // hay algo que enseñar
}

func (s *Server) envShip(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx, p := r.Context(), ref.Project
	name := r.PathValue("name")
	if !s.deploys.CanView(ctx, s.depWho(r, u).Actor, p) {
		s.notFound(w, r)
		return
	}
	pg, err := s.dbPage(ctx, ref, u, "entornos", "Qué sale en "+name, Crumb{Label: "Entornos", Href: ref.Base() + "/entornos"},
		Crumb{Label: name, Href: ref.Base() + "/entornos/" + name}, Crumb{Label: "Qué sale"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := EnvShipVM{Page: pg, Base: ref.Base(), Env: name}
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
			vm.Alert = "Escribe los dos puntos como número de cambio, por ejemplo @35 y @42."
			vm.FromText, vm.ToText = q.Get("desde"), q.Get("hasta")
			s.render(w, r, http.StatusBadRequest, envShipView(vm))
			return
		}
	}
	vm.FromText, vm.ToText = txs(from), txs(to)
	status := http.StatusOK
	switch {
	case from > tip || to > tip:
		vm.Alert, status = "El tronco va en "+txs(tip)+": ese cambio todavía no existe.", http.StatusBadRequest
	case to == 0:
		vm.Alert = "No hay nada que subir: el tronco todavía no tiene cambios."
	case from == to:
		vm.Alert = "Los dos puntos son el mismo cambio, " + txs(to) + ": no sale nada."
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
		switch {
		case vm.Back:
			vm.Heading = "Qué se retira de " + name + " al volver de " + txs(from) + " a " + txs(to)
		case past:
			vm.Heading = "Qué subió a " + name
		default:
			vm.Heading = "Qué sale en " + name
		}
		listed := 0
		for _, g := range vm.Sh.Summary.Tasks {
			listed += len(g.Items)
		}
		if vm.Sh.Summary.Truncated {
			vm.Others = max(vm.Sh.Summary.Total-listed, 0)
		}
		vm.Ready = true
		vm.Text = vm.Sh.Text(vm.Heading)
		if !past && !vm.Back && pg.Status != nil && pg.Status.VerifyOn {
			if green := max(pg.Status.Green, pg.Status.GreenFull); to > green {
				vm.Warning = txs(to) + " todavía no pasó la verificación."
				if green > 0 {
					vm.Warning += " El último verificado es " + txs(green) + "."
				}
			} else if change, revert, err := s.deploys.Broken(ctx, p, to); err != nil {
				s.logErr(r, err)
			} else if change != 0 {
				vm.Warning = txs(to) + " todavía incluye " + txs(change) + ", que el verificador revirtió en " + txs(revert) + "."
			}
		}
	}
	s.render(w, r, status, envShipView(vm))
}

// parseShipTx admite @0, que es «desde el principio».
func parseShipTx(raw string) (uint64, bool) {
	n, err := strconv.ParseUint(strings.TrimPrefix(raw, "@"), 10, 63)
	return n, err == nil
}
