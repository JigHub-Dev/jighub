package web

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/a-h/templ"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/trunks"
	"jighub/internal/web/ui"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func init() {
	flashAdd("tronco-creado", "ok", textos.RevisionTroncoAvisoTroncoCreado)
	flashAdd("tronco-cerrado", "ok", textos.RevisionTroncoAvisoTroncoCerrado)
	flashAdd("tronco-ajustes", "ok", textos.RevisionTroncoAvisoTroncoAjustes)
	flashAdd("marcador-creado", "ok", textos.RevisionTroncoAvisoMarcadorCreado)
	flashAdd("marcador-movido", "ok", textos.RevisionTroncoAvisoMarcadorMovido)
	flashAdd("marcador-borrado", "ok", textos.RevisionTroncoAvisoMarcadorBorrado)
	flashAdd("marcadores-protegidos", "ok", textos.RevisionTroncoAvisoMarcadoresProtegidos)
}

func (s *Server) registerTroncos(p *http.ServeMux) {
	const b = "/{org}/{proj}"
	p.HandleFunc("GET "+b+"/troncos", s.project(s.trunksPage))
	p.HandleFunc("GET "+b+"/troncos/ver", s.project(s.trunkView))
	p.HandleFunc("GET "+b+"/selector-tronco", s.project(s.trunkSelectorFragment))
	p.HandleFunc("POST "+b+"/troncos", s.project(s.writer(authz.ProjectLand, s.trunkCreate)))
	p.HandleFunc("POST "+b+"/troncos/cerrar", s.project(s.writer(authz.ProjectLand, s.trunkClose)))
	p.HandleFunc("POST "+b+"/troncos/ajustes", s.project(s.writer(authz.ProjectSettings, s.trunkSettings)))
	p.HandleFunc("POST "+b+"/marcadores", s.project(s.writer(authz.ProjectLand, s.markerCreate)))
	p.HandleFunc("POST "+b+"/marcadores/protegidos", s.project(s.writer(authz.ProjectSettings, s.protectedSave)))
	p.HandleFunc("POST "+b+"/marcadores/mover", s.project(s.writer(authz.ProjectLand, s.markerMove)))
	p.HandleFunc("POST "+b+"/marcadores/borrar", s.project(s.writer(authz.ProjectLand, s.markerDelete)))
}

// principalState arma el estado de `principal` con lo que la web ya leyó de jigd.
func (s *Server) principalState(ctx context.Context, ref vbase.ProjectRef, st vbase.Status) trunks.PrincipalState {
	ps := trunks.PrincipalState{Tip: st.Tip, Green: st.Green, GreenFull: st.GreenFull, Incident: st.Incident, Reverts: st.Reverts, Folders: st.Busy}
	if st.Tip > 0 {
		if rec, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: ref.Project.ID, Tx: int64(st.Tip)}); err == nil {
			ps.TipAt = rec.LandedAt.Time
		}
	}
	return ps
}

// markerChips son los marcadores de `principal` por @N, listos para pintar junto a cada cambio del tronco (sin @verde, que ya tiene su marca).
func (s *Server) markerChips(ctx context.Context, ref vbase.ProjectRef, st vbase.Status) map[uint64][]ui.MarkerChip {
	ms, err := memo(s.cache, "markers:"+ref.Project.ID.String()+":"+strconv.FormatUint(st.Tip, 10), 5*time.Second, func() ([]trunks.Marker, error) {
		return s.trunks.Markers(ctx, ref.Project, s.principalState(ctx, ref, st))
	})
	out := map[uint64][]ui.MarkerChip{}
	if err != nil {
		return out
	}
	for _, m := range ms {
		if m.Name == "verde" {
			continue
		}
		out[m.Tx] = append(out[m.Tx], ui.MarkerChip{Name: m.Name, Kind: m.Kind})
	}
	return out
}

// ---------- página de troncos y marcadores ----------

// markerHistoryShown son los movimientos que caben en la fila.
const markerHistoryShown = 20

// markerRow arma la fila: a dónde lleva el @N (la ficha en principal, el código en otro tronco) y, de un móvil, su último movimiento.
func (s *Server) markerRow(ctx context.Context, ref vbase.ProjectRef, sel string, m trunks.Marker) vcodigo.MarkerRow {
	row := vcodigo.MarkerRow{Marker: m, Href: vbase.TxHref(ref.Base(), m.Tx)}
	if sel != trunks.Principal {
		row.Href = ref.Base() + "/arbol/" + vbase.RefSeg(sel, m.Tx)
	}
	if m.Kind != "moving" {
		return row
	}
	h, err := s.jd.MarkHistory(jigd.WithTrunk(ctx, sel), ref.Project.JigdProject, m.Name)
	if err != nil || len(h) == 0 { // sin historia queda lo de su creación
		return row
	}
	if last := h[len(h)-1]; last.Op == "move" {
		row.MovedFrom, row.By, row.Reason, row.At = last.From, last.By, last.Reason, time.UnixMilli(last.TimeMs)
		row.History = slices.Clone(h[max(0, len(h)-markerHistoryShown):])
		slices.Reverse(row.History)
	}
	return row
}

func (s *Server) trunksPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	s.trunksRender(w, r, ref, u, trunkParam(r.URL.Query().Get("tronco")), "", http.StatusOK, nil)
}

// trunksRender pinta la página de troncos; sel es el tronco cuyos marcadores se enseñan ("" es `principal`).
func (s *Server) trunksRender(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, sel, alert string, status int, fill func(*vcodigo.TrunksVM)) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "troncos", textos.RevisionTroncoTitulo.T(ctx), vbase.Crumb{Label: textos.BarraTroncos.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := vcodigo.TrunksVM{Page: pg, Base: ref.Base(), Alert: vbase.Capitalize(alert), Tip: pg.Status.Tip, Sel: trunks.Principal, SelOpen: true}
	vm.CanLand = s.can(ctx, u, authz.ProjectLand, ref)
	vm.CanSet = s.can(ctx, u, authz.ProjectSettings, ref)
	ps := s.principalState(ctx, ref, *pg.Status)
	if vm.Trunks, vm.Ov, vm.Settings, err = s.trunks.List(ctx, ref.Project, ps); err != nil {
		s.jigdFail(w, r, err)
		return
	}
	s.titleMotives(ctx, ref.Project.ID, motiveFields(vm.Trunks, func(t *trunks.Trunk) *string { return &t.Purpose })...)
	mps, mtip := ps, vm.Tip
	for _, t := range vm.Trunks {
		if sel != "" && t.Name == sel {
			vm.Sel, vm.SelOpen, mps, mtip = t.Name, t.State == "open", trunks.PrincipalState{}, t.Tip
			break
		}
	}
	ms, err := s.trunks.Markers(jigd.WithTrunk(ctx, vm.Sel), ref.Project, mps)
	if err != nil {
		s.fail(w, r, http.StatusBadGateway, textos.RevisionTroncoNoLeerMarcadores.T(ctx), err.Error())
		return
	}
	patterns, err := s.trunks.Protected(ctx, ref.Project.ID)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.RevisionTroncoNoLeerAjustes.T(ctx), err.Error())
		return
	}
	if u != nil && u.Kind != "agent" && vm.Sel == trunks.Principal && s.pool != nil {
		if _, vm.Following, err = s.relWatches().Get(ctx, ref.Project.ID, u.ID); err != nil {
			s.logErr(r, err) // sin saber qué sigue, la página sale sin los botones
		} else {
			vm.CanFollow = true
		}
	}
	vm.Protected = strings.Join(patterns, "\n")
	for _, m := range ms {
		row := s.markerRow(ctx, ref, vm.Sel, m)
		if m.Kind != "auto" {
			row.Guard, _ = trunks.ProtectedBy(patterns, m.Name)
		}
		vm.Markers = append(vm.Markers, row)
	}
	if len(vm.Trunks) > 0 {
		vm.Grafts = vm.Trunks[0].GraftsIn
		if len(vm.Grafts) > 30 {
			vm.Grafts = vm.Grafts[:30]
		}
	}
	vm.FKind, vm.FTx = "fixed", strconv.FormatUint(mtip, 10)
	if fill != nil {
		fill(&vm)
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		vm.Flash, vm.FlashKind = text, kind
	}
	s.render(w, r, status, vcodigo.TrunksPageView(vm))
}

// txRangeText dice qué @N admite un formulario de marcador.
func txRangeText(ctx context.Context, tip uint64) string {
	return textos.RevisionTroncoRangoN.T(ctx, tip)
}

func (s *Server) txFromForm(v string, tip uint64) (uint64, bool) {
	v = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(v), "@"))
	if v == "" {
		return tip, tip > 0
	}
	n, err := strconv.ParseUint(v, 10, 64)
	return n, err == nil && n >= 1 && n <= tip
}

func trunkActor(u store.User) trunks.Actor {
	a := trunks.Actor{Kind: "user", ID: &u.ID, Name: u.Handle, ResponsibleID: &u.ID}
	if u.Kind == "agent" {
		a.Kind = "agent"
		a.ResponsibleID = u.ResponsibleUserID
	}
	return a
}

// trunkFail muestra el fallo de una operación sobre troncos: los de jig con texto para la persona (cupo, nombre repetido, tronco
// cerrado) tal cual, y el resto como fallo de jig.
func (s *Server) trunkFail(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, sel string, err error, fill func(*vcodigo.TrunksVM)) {
	if !trunks.IsUserError(err) {
		s.logErr(r, err)
		s.trunksRender(w, r, ref, u, sel, textos.RevisionTroncoJigNoPudo.T(r.Context(), jigd.PlainIn(r.Context(), err)), http.StatusBadGateway, fill)
		return
	}
	s.trunksRender(w, r, ref, u, sel, idioma.Mensaje(r.Context(), err), http.StatusUnprocessableEntity, fill)
}

func (s *Server) trunkCreate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	name, purpose, from, keep := strings.TrimSpace(r.FormValue("nombre")), strings.TrimSpace(r.FormValue("proposito")), strings.TrimSpace(r.FormValue("desde")), r.FormValue("conservar") == "1"
	fill := func(v *vcodigo.TrunksVM) { v.FName, v.FPurpose, v.FOrigin, v.FKeep = name, purpose, from, keep }
	origin, err := trunks.ParseOrigin(from)
	if err != nil {
		s.trunksRender(w, r, ref, &u, "", idioma.Mensaje(r.Context(), err), http.StatusUnprocessableEntity, fill)
		return
	}
	if err := s.trunks.Create(r.Context(), ref.Project, trunkActor(u), trunks.CreateInput{Name: name, Purpose: purpose, Origin: origin, Keep: keep}); err != nil {
		s.trunkFail(w, r, ref, &u, "", err, fill)
		return
	}
	s.setFlash(w, "tronco-creado")
	http.Redirect(w, r, vcodigo.TrunkHref(ref.Base(), name), http.StatusSeeOther)
}

// trunkClose cierra un tronco (`tronco`) con un motivo opcional (`motivo`). volver=ver devuelve a la página del tronco.
func (s *Server) trunkClose(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	name := strings.TrimSpace(r.FormValue("tronco"))
	if err := s.trunks.Close(r.Context(), ref.Project, trunkActor(u), name, r.FormValue("motivo"), ""); err != nil {
		s.trunkFail(w, r, ref, &u, "", err, nil)
		return
	}
	s.setFlash(w, "tronco-cerrado")
	if r.FormValue("volver") == "ver" && trunkParam(name) != "" {
		http.Redirect(w, r, vcodigo.TrunkHref(ref.Base(), name), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, ref.Base()+"/troncos", http.StatusSeeOther)
}

func (s *Server) trunkSettings(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	per, _ := strconv.Atoi(strings.TrimSpace(r.FormValue("por_responsable")))
	st := trunks.Settings{PerOwner: per, PrincipalPurpose: strings.TrimSpace(r.FormValue("proposito"))}
	if err := s.trunks.SaveSettings(r.Context(), ref.Project.ID, st); err != nil {
		if !trunks.IsUserError(err) {
			s.fail(w, r, http.StatusInternalServerError, textos.RevisionTroncoNoSeGuardaronAjustes.T(r.Context()), err.Error())
			return
		}
		s.trunksRender(w, r, ref, &u, "", idioma.Mensaje(r.Context(), err), http.StatusUnprocessableEntity, nil)
		return
	}
	s.audit.Log(r.Context(), audit.TrunkSettings(ref.Project.OrgID, ref.Project.ID, clientIP(r), st.PerOwner).By(authz.ActorOf(u)))
	s.setFlash(w, "tronco-ajustes")
	http.Redirect(w, r, ref.Base()+"/troncos", http.StatusSeeOther)
}

// protectedSave guarda los patrones protegidos (uno por línea o separados por comas).
func (s *Server) protectedSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	written := r.FormValue("patrones")
	list := strings.FieldsFunc(written, func(c rune) bool { return c == ',' || unicode.IsSpace(c) })
	if _, err := s.trunks.SaveProtected(r.Context(), ref.Project, trunkActor(u), list); err != nil {
		if !trunks.IsUserError(err) {
			s.fail(w, r, http.StatusInternalServerError, textos.RevisionTroncoNoSeGuardaronAjustes.T(r.Context()), err.Error())
			return
		}
		s.trunksRender(w, r, ref, &u, "", idioma.Mensaje(r.Context(), err), http.StatusUnprocessableEntity, func(v *vcodigo.TrunksVM) { v.Protected = written })
		return
	}
	s.setFlash(w, "marcadores-protegidos")
	http.Redirect(w, r, ref.Base()+"/troncos", http.StatusSeeOther)
}

// markerTrunk lee el tronco del formulario de un marcador (campo `tronco`; vacío es `principal`) y dice hasta qué @N llega.
func (s *Server) markerTrunk(ctx context.Context, ref vbase.ProjectRef, r *http.Request) (sel string, tip uint64, err error) {
	sel = trunkParam(r.FormValue("tronco"))
	if sel == "" {
		st, err := s.loadStatus(ctx, ref.Project)
		return "", st.Tip, err
	}
	res, err := s.jd.Trunks(ctx, ref.Project.JigdProject)
	if err != nil {
		return sel, 0, err
	}
	t, ok := res.Find(sel)
	if !ok {
		return sel, 0, &jigd.Error{Op: "trunks", Code: "NotFound", Message: textos.RevisionTroncoNoExisteEse.T(ctx, sel)}
	}
	return sel, t.Tip, nil
}

func (s *Server) markerCreate(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	sel, tip, err := s.markerTrunk(ctx, ref, r)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	name, kind, reason := strings.TrimSpace(strings.TrimPrefix(r.FormValue("nombre"), "@")), r.FormValue("tipo"), strings.TrimSpace(r.FormValue("motivo"))
	fill := func(v *vcodigo.TrunksVM) {
		v.FMarker, v.FKind, v.FTx, v.FReason = name, kind, r.FormValue("cambio"), reason
	}
	tx, ok := s.txFromForm(r.FormValue("cambio"), tip)
	if !ok {
		s.trunksRender(w, r, ref, &u, sel, txRangeText(ctx, tip), http.StatusUnprocessableEntity, fill)
		return
	}
	if err := s.trunks.CreateMarker(jigd.WithTrunk(ctx, sel), ref.Project, trunkActor(u), name, kind, tx, reason); err != nil {
		s.markerFail(w, r, ref, &u, sel, err, fill)
		return
	}
	s.setFlash(w, "marcador-creado")
	http.Redirect(w, r, vcodigo.TrunksListHref(ref.Base(), sel, "marcadores"), http.StatusSeeOther)
}

func (s *Server) markerFail(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User, sel string, err error, fill func(*vcodigo.TrunksVM)) {
	s.trunkFail(w, r, ref, u, sel, err, fill)
}

// markerDelete borra un marcador.
func (s *Server) markerDelete(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	sel := trunkParam(r.FormValue("tronco"))
	if err := s.trunks.DeleteMarker(jigd.WithTrunk(r.Context(), sel), ref.Project, trunkActor(u), strings.TrimSpace(r.FormValue("nombre")), "borrado desde jighub"); err != nil {
		s.markerFail(w, r, ref, &u, sel, err, nil)
		return
	}
	s.setFlash(w, "marcador-borrado")
	http.Redirect(w, r, vcodigo.TrunksListHref(ref.Base(), sel, "marcadores"), http.StatusSeeOther)
}

// markerMove mueve un marcador móvil a otro @N.
func (s *Server) markerMove(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	ctx := r.Context()
	sel, tip, err := s.markerTrunk(ctx, ref, r)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	tx, ok := s.txFromForm(r.FormValue("cambio"), tip)
	if !ok {
		s.trunksRender(w, r, ref, &u, sel, txRangeText(ctx, tip), http.StatusUnprocessableEntity, nil)
		return
	}
	if err := s.trunks.MoveMarker(jigd.WithTrunk(ctx, sel), ref.Project, trunkActor(u), strings.TrimSpace(r.FormValue("nombre")), tx, strings.TrimSpace(r.FormValue("motivo"))); err != nil {
		s.markerFail(w, r, ref, &u, sel, err, nil)
		return
	}
	s.setFlash(w, "marcador-movido")
	http.Redirect(w, r, vcodigo.TrunksListHref(ref.Base(), sel, "marcadores"), http.StatusSeeOther)
}

// ---------- selector de tronco ----------

// trunkSelectorFragment es el fragmento htmx del selector: se pide al cargar la página (así las vistas de código no cargan nada más).
// `?tronco=` dice cuál se está mirando; sin él es `principal`.
func (s *Server) trunkSelectorFragment(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	name := trunkParam(r.URL.Query().Get("tronco")) // "" es principal
	cur := name
	if cur == "" {
		cur = trunks.Principal
	}
	st, err := s.loadStatus(ctx, ref.Project)
	if err != nil {
		s.render(w, r, http.StatusOK, s.selectorDown(r, ref.Base(), name))
		return
	}
	vista := "codigo"
	if r.URL.Query().Get("vista") == "tronco" {
		vista = "tronco"
	}
	ps := s.principalState(ctx, ref, st)
	ts, ov, _, err := s.trunks.List(ctx, ref.Project, ps)
	if err != nil {
		s.render(w, r, http.StatusOK, s.selectorDown(r, ref.Base(), name))
		return
	}
	mctx, mps := ctx, ps
	if cur != trunks.Principal {
		mctx, mps = jigd.WithTrunk(ctx, cur), trunks.PrincipalState{}
	}
	ms, err := s.trunks.Markers(mctx, ref.Project, mps)
	if err != nil {
		s.logErr(r, err)
	}
	vm := vcodigo.SelectorVM{Base: ref.Base(), Rel: strings.TrimSpace(r.URL.Query().Get("ruta")), Trunks: ts, Ov: ov, Current: cur, Vista: vista, MarkersFailed: err != nil}
	for _, m := range ms {
		pref := "@" // `@N` es de principal; en otro tronco, `tronco@N` (el nombre con `~` por `/`)
		if cur != trunks.Principal {
			pref = vbase.TrunkSlug(cur) + "@"
		}
		href := ref.Base() + "/ir?ref=" + pref + strconv.FormatUint(m.Tx, 10) + "&ruta=" + vbase.Qs(vm.Rel)
		vm.Markers = append(vm.Markers, vcodigo.MarkerRow{Marker: m, Href: href})
	}
	w.Header().Set("Cache-Control", "private, max-age=5")
	if r.URL.Query().Get("solo") == "listas" {
		s.render(w, r, http.StatusOK, vcodigo.TrunkLists(vm))
		return
	}
	s.render(w, r, http.StatusOK, vcodigo.TrunkSelectorView(vm))
}

// selectorDown es lo que queda del selector cuando jigd no da los troncos: el enlace a Troncos. Si quien pide son solo las listas
// (el selector de Código), basta el pie, sin otro botón dentro del panel.
func (s *Server) selectorDown(r *http.Request, base, name string) templ.Component {
	if r.URL.Query().Get("solo") == "listas" {
		return vcodigo.TrunkListsDown(base)
	}
	return vcodigo.SelectorFallback(base, name)
}
