package web

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/jigd"
	"jighub/internal/llevar"
	"jighub/internal/store"
	"jighub/internal/trunks"
	"jighub/internal/web/ui"
)

// «Llevar a una versión» desde la página de un cambio: lo que hace `jig graft` (docs/CODIGO.md, «Llevar un cambio a una versión»).
// La regla está en internal/llevar: aquí, quién puede, la página que enseña adónde puede ir y la confirmación con el motivo.

func init() {
	flashTexts["llevado-ok"] = [2]string{"ok", "El cambio entró también en el tronco que elegiste. Debajo del motivo dice en cuál y con qué número."}
	flashTexts["llevado-ya"] = [2]string{"info", "Ese tronco ya traía el cambio. No se aplicó otra vez."}
	flashTexts["llevado-retenido"] = [2]string{"info", "No entró todavía: quedó esperando una aprobación."}
}

// El destino viaja en `destino`: `tronco` es el tronco que se mira en el resto de la web.
func (s *Server) registerLlevar(p *http.ServeMux) {
	const b = "/{org}/{proj}/cambio/{tx}/llevar"
	p.HandleFunc("GET "+b, s.project(s.carryOpen))
	// Como al revertir: writer(project.propose) pone el tope del cuerpo y los bloqueos de la comunidad; carryGate exige `project.land`.
	p.HandleFunc("POST "+b, s.project(s.writer(authz.ProjectPropose, s.carryPost)))
}

func (s *Server) carrier() llevar.Service {
	return llevar.Service{JD: s.jd, Q: s.q, Gate: s.exch.PuedeEntrar}
}

// carryHref es el botón «Llevar a una versión» de la página de @tx; vacío para quien no puede o si el proyecto no tiene versiones
// ni otro tronco abierto. released dice que la página ya sabe de alguna versión.
func (s *Server) carryHref(r *http.Request, ref ProjectRef, u *store.User, tx uint64, released bool) string {
	ctx := r.Context()
	if u == nil || tx <= 1 || ref.Project.ArchivedAt.Valid || !s.can(ctx, u, authz.ProjectLand, ref) || s.otroTronco(r, ref.Project) != "" {
		return ""
	}
	if !released && len(s.openBranches(ctx, ref.Project)) == 0 {
		return ""
	}
	return txHref(ref.Base(), tx) + "/llevar"
}

// openBranches son los troncos abiertos que no son principal ni la copia de una propuesta. Si jig no los da, ninguno.
func (s *Server) openBranches(ctx context.Context, p store.Project) []jigd.TrunkInfo {
	res, err := s.trunkList(ctx, p)
	if err != nil {
		return nil
	}
	var out []jigd.TrunkInfo
	for _, t := range res.Trunks {
		if t.Name != trunks.Principal && trunks.ProposalOf(t.Name) == 0 && !t.IsClosed() {
			out = append(out, t)
		}
	}
	return out
}

// graftedNow es adónde se injertó @tx según jig. La ficha de un cambio se guarda para siempre, pero un `jig graft` posterior la
// cambia: con otros troncos se vuelve a pedir cuando alguno de ellos avanza. Si jig no contesta, vale lo guardado.
func (s *Server) graftedNow(ctx context.Context, p store.Project, tx uint64, kept []jigd.GraftTo) []jigd.GraftTo {
	var tips strings.Builder
	for _, t := range s.openBranches(ctx, p) {
		fmt.Fprintf(&tips, "%s@%d,", t.Name, t.Tip)
	}
	if tips.Len() == 0 {
		return kept
	}
	now, err := memo(s.cache, fmt.Sprintf("grafted:%s:%d:%s", jigKey(p), tx, tips.String()), time.Hour, func() ([]jigd.GraftTo, error) {
		sh, err := s.jd.Show(jigd.WithTrunk(ctx, ""), p.JigdProject, tx)
		return sh.ServerSaw.GraftedTo, err
	})
	if err != nil {
		return kept
	}
	return now
}

// carried dice, con la misma función que «dónde está» y «qué le falta» (trunks.Chain), dónde está hoy un cambio que se injertó:
// also son los troncos que se nombran en su cabecera y gone, aquellos a los que fue y ya no lo tienen. En la historia de otro
// tronco solo hay la ficha de jig. Si no se pueden leer las reversiones no se nombra ninguno.
func (s *Server) carried(ctx context.Context, p store.Project, tx uint64, out []trunks.Graft) (also []trunks.Graft, gone map[string]bool) {
	sent := alsoOn(out)
	if len(sent) == 0 || jigd.TrunkOf(ctx) != "" {
		return sent, nil
	}
	list, err := s.trunkList(ctx, p)
	var where map[string]trunks.Presence
	if err == nil {
		var tips strings.Builder
		for _, t := range list.Trunks {
			if t.Name != trunks.Principal {
				fmt.Fprintf(&tips, "%s@%d,", t.Name, t.Tip)
			}
		}
		// Empieza como la clave de graftedNow: llevarlo desde aquí la olvida.
		where, err = memo(s.cache, fmt.Sprintf("grafted:%s:%d:where:%d:%s", jigKey(p), tx, len(out), tips.String()), time.Hour, func() (map[string]trunks.Presence, error) {
			graph := trunks.FromInfos(list.Trunks)
			trunks.AddGrafts(graph, out)
			return trunks.NewChain(graph, trunks.ProjectReverts(s.jd, s.q, p)).Where(ctx, tx)
		})
	}
	if err != nil {
		slog.WarnContext(ctx, "troncos: no se pudo saber dónde está un cambio injertado", "tx", tx, "error", err)
		return nil, nil
	}
	for _, name := range slices.Sorted(maps.Keys(where)) {
		if w := where[name]; w.As > 0 && trunks.ProposalOf(name) == 0 {
			also = append(also, trunks.Graft{ToTrunk: name, ToTx: w.As})
		}
	}
	gone = map[string]bool{}
	for _, g := range sent {
		if _, has := where[g.ToTrunk]; !has {
			gone[g.ToTrunk] = true
		}
	}
	return also, gone
}

// alsoOn son los injertos de un cambio que se nombran en su cabecera: los que fueron a un tronco que no es la copia de una propuesta.
func alsoOn(out []trunks.Graft) []trunks.Graft {
	var list []trunks.Graft
	for _, g := range out {
		if g.ToTrunk != "" && g.ToTrunk != trunks.Principal && trunks.ProposalOf(g.ToTrunk) == 0 {
			list = append(list, g)
		}
	}
	return list
}

// forgetCarried olvida lo guardado al llevar @tx: el destino avanzó y la ficha de @tx dice ahora dónde más está.
func (s *Server) forgetCarried(p store.Project, tx uint64) {
	s.forgetReverted(p, tx)
	s.cache.drop("trunks-list:"+jigKey(p), "grafted:"+jigKey(p)+":"+strconv.FormatUint(tx, 10)+":", "approvals:"+jigKey(p))
}

// LlevarVM es la página que dice adónde puede ir un cambio y lo lleva.
type LlevarVM struct {
	Page
	Tx, RevertedBy                 uint64
	Motive                         string // el de @N
	Base                           string // «/organización/proyecto»
	Action, CancelHref, TrunksHref string
	Targets                        []llevar.Target
	Without                        []llevar.Version
	Selected                       llevar.Target   // Trunk vacío: todavía no se eligió
	Preview                        *llevar.Preview // nil: sin elegir, o no se pudo ensayar
	Reason, Alert                  string
	Key                            string // identifica este envío: repetido, jig contesta lo de la primera vez
	Blocked                        string // un freno no deja entrar cambios ahora
	Steps                          string // las órdenes para resolver un choque desde una máquina
}

func (vm LlevarVM) choose(trunk string) string {
	return vm.Action + "?destino=" + url.QueryEscape(trunk)
}

func (vm LlevarVM) on(trunk string, tx uint64) string {
	return ui.TrunkChangeHref(vm.Base, trunk, tx)
}

func versionLabel(v llevar.Version) string {
	if v.Draft {
		return v.Tag + " (en preparación)"
	}
	return v.Tag
}

func (s *Server) carryGate(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (uint64, bool) {
	switch {
	case u == nil:
		s.toLogin(w, r)
		return 0, false
	case !s.can(r.Context(), u, authz.ProjectLand, ref):
		s.deny(w, r, ref)
		return 0, false
	case ref.Project.ArchivedAt.Valid:
		s.fail(w, r, http.StatusForbidden, "Este proyecto está archivado", "Un proyecto archivado es de solo lectura. Quien es dueño puede reabrirlo en Ajustes → Avanzado.")
		return 0, false
	}
	if t := s.otroTronco(r, ref.Project); t != "" {
		s.fail(w, r, http.StatusNotFound, "Solo se llevan cambios de principal", "De "+t+" a otro tronco se injerta con jig graft.")
		return 0, false
	}
	tx, ok := parseTx(r)
	if !ok {
		s.notFound(w, r)
	}
	return tx, ok
}

// carryFail responde a un fallo que no deja ni pintar la página.
func (s *Server) carryFail(w http.ResponseWriter, r *http.Request, err error) {
	if e := llevar.Explain(err); e != nil && !jigd.IsNotFound(err) {
		s.fail(w, r, e.Status, "No se puede llevar desde aquí", e.Msg)
		return
	}
	s.jigdFail(w, r, err)
}

// carryShow pinta la página. trunk es el destino elegido ("" ninguno); clashes, el choque de un envío que no entró; alert y reason
// son de un envío anterior.
func (s *Server) carryShow(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User, tx uint64, status int, trunk, reason, alert string, clashes *llevar.ClashError) {
	ctx := r.Context()
	svc := s.carrier()
	ov, err := svc.Targets(ctx, ref.Project, tx, true) // quien llega hasta aquí puede ver los borradores de versión
	if err != nil {
		s.carryFail(w, r, err)
		return
	}
	n := "@" + strconv.FormatUint(tx, 10)
	base := txHref(ref.Base(), tx)
	pg, err := s.projectPage(ctx, ref, &u, "tronco", "Llevar "+n+" a una versión",
		Crumb{Label: "Tronco", Href: ref.Base() + "/tronco"}, Crumb{Label: n, Href: base}, Crumb{Label: "Llevar a una versión"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := LlevarVM{Page: pg, Tx: tx, RevertedBy: ov.Change.RevertedBy, Motive: ov.Change.Motive, Base: ref.Base(), Action: base + "/llevar",
		CancelHref: base, TrunksHref: ref.Base() + "/troncos", Targets: ov.Targets, Without: ov.Without, Reason: reason, Alert: alert, Key: rand.Text()}
	s.titleMotives(ctx, ref.Project.ID, &vm.Motive)
	if v := s.exch.PuedeEntrar(ctx, actorOf(&u), ref.Project); v != nil {
		vm.Blocked = v.Motivo
	}
	if trunk != "" {
		t, ok := ov.Target(trunk)
		switch {
		case !ok:
			vm.Alert, status = llevar.NoTarget(trunk).Msg, http.StatusNotFound
		case clashes != nil:
			vm.Selected, vm.Preview = t, &llevar.Preview{Tip: clashes.Tip, Clashes: clashes.Clashes}
		default:
			vm.Selected = t
			pre, err := svc.Rehearse(ctx, ref.Project, tx, t, u)
			if err == nil {
				vm.Preview = &pre
				break
			}
			e := llevar.Explain(err)
			if e == nil {
				s.logErr(r, err)
				s.jigdFail(w, r, err)
				return
			}
			vm.Alert, status = e.Msg, e.Status
		}
		if vm.Preview != nil && len(vm.Preview.Clashes) > 0 {
			vm.Steps = llevar.NextSteps(ref.Project.JigdProject, trunk, tx, reason)
		}
	}
	if vm.Selected.Trunk != "" && vm.Blocked == "" {
		msg, err := svc.Frozen(ctx, ref.Project, vm.Selected.Trunk)
		if err != nil {
			s.logErr(r, err)
		}
		vm.Blocked = msg
	}
	s.render(w, r, status, carryPage(vm))
}

func (s *Server) carryOpen(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	tx, ok := s.carryGate(w, r, ref, u)
	if !ok {
		return
	}
	if _, view := s.edicion.limiters(); !view.allow(u.ID.String()) {
		s.fail(w, r, http.StatusTooManyRequests, "Demasiadas vistas previas seguidas", overRate(w, r, view, u.ID.String(), editViews))
		return
	}
	s.carryShow(w, r, ref, *u, tx, http.StatusOK, strings.TrimSpace(r.URL.Query().Get("destino")), "", "", nil)
}

func (s *Server) carryPost(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	tx, ok := s.carryGate(w, r, ref, &u)
	if !ok {
		return
	}
	trunk, reason := strings.TrimSpace(r.PostFormValue("destino")), strings.TrimSpace(r.PostFormValue("motivo"))
	if save, _ := s.edicion.limiters(); !save.allow(u.ID.String()) {
		s.fail(w, r, http.StatusTooManyRequests, "Has hecho muchos cambios seguidos", overRate(w, r, save, u.ID.String(), editSaves))
		return
	}
	if msg := llevar.CheckMotive(reason); msg != "" {
		s.carryShow(w, r, ref, u, tx, http.StatusUnprocessableEntity, trunk, reason, msg, nil)
		return
	}
	out, err := s.carrier().Apply(ctx, actorOf(&u), ref.Project, tx, trunk, u, reason, r.PostFormValue("envio"))
	if err != nil {
		var clash *llevar.ClashError
		if errors.As(err, &clash) {
			s.carryShow(w, r, ref, u, tx, http.StatusConflict, trunk, reason, "", clash)
			return
		}
		e := llevar.Explain(err)
		if e == nil {
			s.logErr(r, err)
			s.jigdFail(w, r, err)
			return
		}
		s.carryShow(w, r, ref, u, tx, e.Status, trunk, reason, e.Msg, nil)
		return
	}
	s.forgetCarried(ref.Project, tx)
	if !out.Already {
		detail := map[string]any{"source": tx, "trunk": trunk, "proyecto": ref.Project.Slug}
		if out.Pending {
			detail["pending"], detail["approval"] = true, out.Approval
		} else {
			detail["as"] = out.Tx
		}
		s.audit.Log(context.WithoutCancel(ctx), audit.Event{OrgID: &ref.Org.ID, Action: "code.graft", ResourceKind: "project", ResourceID: ref.Project.ID.String(), Detail: detail, IP: clientIP(r)}.By(authz.ActorOf(u)))
	}
	switch {
	case out.Pending:
		s.setFlash(w, "llevado-retenido")
		http.Redirect(w, r, txHref(ref.Base(), tx)+"/llevar?destino="+url.QueryEscape(trunk), http.StatusSeeOther)
		return
	case out.Already:
		s.setFlash(w, "llevado-ya")
	default:
		s.setFlash(w, "llevado-ok")
	}
	http.Redirect(w, r, txHref(ref.Base(), tx), http.StatusSeeOther)
}
