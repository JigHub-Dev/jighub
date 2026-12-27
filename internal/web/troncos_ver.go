package web

import (
	"context"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/resumenrev"
	"jighub/internal/resumenrev/cargar"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/trunks"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// La página de un tronco que no es `principal`: resumen, cambios recientes, marcadores e injertos. Lee de jig con `trunk`
// (jigd.WithTrunk). Su código, su historia y su lista de cambios son las pantallas de Código, Tronco e Historia con el tronco en la
// dirección (code_troncos.go); esta página enlaza a ellas.

// trunkLogRows son los cambios recientes que enseña la página de un tronco.
const trunkLogRows = 30

var trunkNameRE = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]{0,63}$`)

// trunkParam devuelve el tronco que pide un `?tronco=` o un campo `tronco`: "" es `principal` (o un valor que no es un nombre de tronco).
func trunkParam(v string) string {
	v = strings.TrimSpace(v)
	if v == trunks.Principal || !trunkNameRE.MatchString(v) {
		return ""
	}
	return v
}

// trunkMissing rellena qué cambios de principal no tiene un tronco que nació de él, o de otro que nació de él; ts es la lista
// de List, por la que se siguen los injertos en cadena.
func (s *Server) trunkMissing(ctx context.Context, p store.Project, ts []trunks.Trunk, vm *vcodigo.TrunkViewVM, tip uint64) {
	origin, ok := trunks.FromPrincipal(ts, vm.T.Name)
	if !ok || vm.T.State == "closed" {
		return
	}
	from := origin + 1
	if tip >= vcodigo.TrunkMissingWindow {
		from = max(from, tip-vcodigo.TrunkMissingWindow+1)
	}
	if from > tip {
		return
	}
	rows, err := s.q.ListTrunkRange(ctx, store.ListTrunkRangeParams{ProjectID: p.ID, Tx: int64(from), Tx_2: int64(tip)})
	var txs []int64
	if err == nil {
		txs, err = s.trunks.Chain(p, ts).Missing(ctx, vm.T.Name, rows, origin)
	}
	if err != nil {
		vm.Notes = append(vm.Notes, ownFault(ctx, textos.RevisionTroncoNoVerFaltan.T(ctx), err))
		return
	}
	missing := map[int64]bool{}
	for _, tx := range txs {
		missing[tx] = true
	}
	vm.MissingTotal = len(missing)
	s.pathsReady(ctx, p) // si el índice de rutas no llega, lo que no se sabe cuenta como programa
	areas, err := cargar.ChangeAreas(ctx, s.pool, p.ID, txs)
	if err != nil {
		vm.Notes = append(vm.Notes, ownFault(ctx, textos.RevisionTroncoNoVerArchivos.T(ctx), err))
	}
	vm.MissingAreas = areas
	for _, r := range rows {
		if !missing[r.Tx] {
			continue
		}
		area := areas[uint64(r.Tx)]
		if resumenrev.InArea(area, resumenrev.AreaProgram) {
			vm.MissingProgram++
		}
		if vm.MissingArea == "" || resumenrev.InArea(area, vm.MissingArea) {
			vm.Missing = append(vm.Missing, r)
		}
	}
	slices.SortFunc(vm.Missing, func(a, b store.TrunkIndex) int { return int(b.Tx - a.Tx) })
	vm.Missing = vm.Missing[:min(len(vm.Missing), vcodigo.TrunkMissingRows)]
	motives := make([]*string, len(vm.Missing))
	for i := range vm.Missing {
		motives[i] = &vm.Missing[i].Motive
	}
	s.titleMotives(ctx, p.ID, motives...)
}

func (s *Server) trunkView(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	name := trunkParam(r.URL.Query().Get("tronco"))
	if name == "" { // `principal` se mira con las pantallas de siempre
		http.Redirect(w, r, vcodigo.TrunkHref(ref.Base(), ""), http.StatusSeeOther)
		return
	}
	pg, err := s.projectPage(ctx, ref, u, "troncos", name, vbase.Crumb{Label: textos.BarraTroncos.T(ctx), Href: ref.Base() + "/troncos"}, vbase.Crumb{Label: name})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	ts, ov, _, err := s.trunks.List(ctx, ref.Project, s.principalState(ctx, ref, *pg.Status))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := vcodigo.TrunkViewVM{Page: pg, Base: ref.Base(), Ov: ov, CanLand: s.can(ctx, u, authz.ProjectLand, ref)}
	if area := r.URL.Query().Get("area"); slices.Contains(resumenrev.Areas, area) {
		vm.MissingArea = area
	}
	found := false
	for _, t := range ts {
		if t.Name == name {
			vm.T, found = t, true
			break
		}
	}
	if !found {
		s.fail(w, r, http.StatusNotFound, textos.RevisionTroncoEseNoExiste.T(ctx), textos.RevisionTroncoNoHayLlamado.T(ctx, name))
		return
	}
	s.titleMotives(ctx, ref.Project.ID, &vm.T.Purpose)
	if kind, text := s.takeFlash(w, r); text != "" {
		vm.Flash, vm.FlashKind = text, kind
	}
	tctx := jigd.WithTrunk(ctx, name)
	broken := vm.T.Incident && vm.T.State != "closed"
	if recs, err := s.jd.Log(tctx, ref.Project.JigdProject, 0, 0, trunkLogRows); err == nil {
		vm.Changes = recs.Records
		for i := range vm.Changes {
			vm.Changes[i].Motive = vm.Changes[i].ListedMotive()
		}
		vm.De = titleListed(ctx, s, ref.Project.ID, vm.Changes, recordTx, recordMotive)
	} else {
		vm.Notes = append(vm.Notes, ownFault(ctx, textos.RevisionTroncoNoLeerCambios.T(ctx), err))
	}
	if ms, err := s.trunks.Markers(tctx, ref.Project, trunks.PrincipalState{}); err == nil {
		for _, m := range ms {
			vm.Markers = append(vm.Markers, s.markerRow(ctx, ref, name, m))
		}
	}
	if broken {
		s.trunkBroken(tctx, ref.Project, &vm)
	}
	s.trunkMissing(ctx, ref.Project, ts, &vm, pg.Status.Tip)
	if s.rels != nil {
		tag, tx, err := s.rels.LatestOnTrunk(ctx, ref.Project, name)
		if err != nil {
			vm.Notes = append(vm.Notes, ownFault(ctx, textos.RevisionTroncoNoLeerVersiones.T(ctx), err))
		}
		vm.LastTag, vm.LastTx, vm.Unreleased = tag, tx, vm.T.Tip-min(vm.T.Tip, tx)
	}
	s.render(w, r, http.StatusOK, vcodigo.TrunkViewPage(vm))
}

// trunkBroken pone en vm qué rompió el tronco: el culpable que señala el verificador o, sin él, los sospechosos.
func (s *Server) trunkBroken(tctx context.Context, p store.Project, vm *vcodigo.TrunkViewVM) {
	v, err := s.jd.VerifyFull(tctx, p.JigdProject)
	if err != nil {
		vm.Notes = append(vm.Notes, ownFault(tctx, textos.RevisionTroncoNoLeerCambios.T(tctx), err))
		return
	}
	in := v.Incident
	if in == nil {
		return
	}
	vm.BrokenID = in.ID
	if rs := in.Responsible; rs != nil {
		vm.Broken, vm.BrokenCulprit = []vbase.Suspect{{Tx: rs.Tx, Agent: rs.Agent, Motive: rs.Motive, Task: rs.Task, Known: true}}, true
	} else {
		for _, tx := range in.Suspects {
			sp := vbase.Suspect{Tx: tx}
			if i := slices.IndexFunc(vm.Changes, func(r jigd.Record) bool { return r.Tx == tx }); i >= 0 {
				c := vm.Changes[i]
				sp.Agent, sp.Motive, sp.Task, sp.Known = c.Agent, c.Motive, c.Task, true
			}
			vm.Broken = append(vm.Broken, sp)
		}
	}
	s.titleMotives(tctx, p.ID, motiveFields(vm.Broken, func(sp *vbase.Suspect) *string { return &sp.Motive })...)
}
