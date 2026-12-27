package web

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/hechos"
	"jighub/internal/idioma"
	"jighub/internal/incidentes"
	"jighub/internal/jigd"
	"jighub/internal/md"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// Incidentes: la lista y la página de cada incidente del verificador, con su línea de tiempo y las notas de postmortem.
// El incidente es de jig (`verify_status`); las notas (`incident_notes`) y el dueño (`incident_owners`) son de jighub.
// Lo que jig no guarda de un incidente (las corridas antiguas) se dice en pantalla (IncidentPageVM.Gaps).

const (
	// Una corrida acaba justo antes de que se abra el incidente que provoca y justo antes de que se cierre.
	runSlackMs = 30 * 1000
	// jig devuelve hasta 200 corridas por llamada.
	incRunsLimit = 200
	// Tope de una nota (caracteres); el mismo que el CHECK de la tabla.
	noteMaxChars = 20000
)

// revertOf es la reversión de un incidente: la que jig anotó con su `incident_id`. Si jig ya no la guarda en su lista, queda al
// menos su @N (`revert_tx` de la historia).
func revertOf(rvs []jigd.Revert, id int64, revertTx *uint64) *jigd.Revert {
	for i := range rvs {
		if rvs[i].IncidentID != nil && *rvs[i].IncidentID == id {
			return &rvs[i]
		}
	}
	if revertTx != nil {
		return &jigd.Revert{RevertTx: *revertTx}
	}
	return nil
}

// incidentRows junta el incidente abierto y la historia de jig, del más reciente al más antiguo.
func incidentRows(v jigd.VerifyFull, nowMs int64) []vadmin.IncidentRow {
	var rows []vadmin.IncidentRow
	if in := v.Incident; in != nil {
		r := vadmin.IncidentRow{ID: in.ID, Open: true, Reason: vcuentas.ReasonLabel(in.Reason), Opened: time.UnixMilli(in.OpenedMs), Ms: nowMs - in.OpenedMs, Culprit: in.Responsible, Data: *in}
		r.Length = vbase.FmtDur(r.Ms)
		r.Revert = revertOf(v.Reverts, in.ID, nil)
		rows = append(rows, r)
	}
	for _, h := range v.History {
		if v.Incident != nil && h.ID == v.Incident.ID {
			continue
		}
		r := vadmin.IncidentRow{ID: h.ID, Reason: vcuentas.ReasonLabel(h.Reason), Opened: time.UnixMilli(h.OpenedMs), Ms: -1, Length: textos.OrgDNoData.En(idioma.ES), Dismissed: h.Dismissed, Culprit: h.Responsible, Data: h.Incident}
		if h.ClosedMs >= h.OpenedMs && h.ClosedMs > 0 {
			r.Closed = time.UnixMilli(h.ClosedMs)
			r.Ms = h.ClosedMs - h.OpenedMs
			r.Length = vbase.FmtDur(r.Ms)
		}
		if h.ClosedBy != nil {
			r.ClosedBy = *h.ClosedBy
		}
		r.Revert = revertOf(v.Reverts, h.ID, h.RevertTx)
		rows = append(rows, r)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		if !rows[i].Opened.Equal(rows[j].Opened) {
			return rows[i].Opened.After(rows[j].Opened)
		}
		return rows[i].ID > rows[j].ID
	})
	return rows
}

// summarize calcula el resumen: cuántos hay y el tiempo medio de recuperación de los que se cerraron con hora.
func summarize(rows []vadmin.IncidentRow) vadmin.IncidentSummary {
	var sm vadmin.IncidentSummary
	var sum, longest int64
	var timed int
	sm.Total = len(rows)
	for _, r := range rows {
		if r.Revert != nil {
			sm.Reverted++
		}
		if r.Open {
			sm.Open++
			continue
		}
		sm.Closed++
		if r.Dismissed != nil {
			continue // descartarlo no es recuperar el verde: no cuenta en el tiempo medio
		}
		if r.Ms < 0 {
			sm.NoClose++
			continue
		}
		timed++
		sum += r.Ms
		if r.Ms > longest {
			longest = r.Ms
		}
	}
	if timed > 0 {
		sm.MTTR = vbase.FmtDur(sum / int64(timed))
		sm.Longest = vbase.FmtDur(longest)
	}
	return sm
}

func (s *Server) verifyFor(ctx context.Context, p store.Project) (jigd.VerifyFull, error) {
	return memo(s.cache, "verifyfull:"+s.llave(ctx, p), 3*time.Second, func() (jigd.VerifyFull, error) { return s.jd.VerifyFull(ctx, p.JigdProject) })
}

// coverageOf es lo que jig sabe de cómo cubrió el verificador un cambio (comparte caché con la pantalla Verificación).
func (s *Server) coverageOf(ctx context.Context, p store.Project, tx uint64) (jigd.Coverage, error) {
	return memo(s.cache, fmt.Sprintf("tests:%s:%d", s.llave(ctx, p), tx), 10*time.Second, func() (jigd.Coverage, error) { return s.jd.Tests(ctx, p.JigdProject, tx) })
}

func incidentHref(ref vbase.ProjectRef, id int64) string {
	return ref.Base() + "/incidentes/" + strconv.FormatInt(id, 10)
}

func (s *Server) incidentList(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	vm, ok := s.incidentListVM(w, r, ref, u)
	if ok {
		s.render(w, r, http.StatusOK, vadmin.IncidentsPage(vm))
	}
}

func (s *Server) incidentListFragment(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	vm, ok := s.incidentListVM(w, r, ref, u)
	if ok {
		s.fragment(w, r, http.StatusOK, vadmin.IncidentsLive(vm))
	}
}

func (s *Server) incidentListVM(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (vadmin.IncidentsVM, bool) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "incidentes", textos.OrgDIncidents.T(ctx), vbase.Crumb{Label: textos.OrgDIncidents.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return vadmin.IncidentsVM{}, false
	}
	s.touch(ref)
	p := ref.Project
	v, err := s.verifyFor(ctx, p)
	if err != nil {
		s.jigdFail(w, r, err)
		return vadmin.IncidentsVM{}, false
	}
	member := s.notesMember(ctx, p, u)
	vm := vadmin.IncidentsVM{Page: pg, Enabled: v.Enabled, Anonymous: u == nil, NotesHidden: !member}
	rows := incidentRows(v, time.Now().UnixMilli())
	owners := map[int64]string{}
	if os, err := s.q.ListIncidentOwners(ctx, p.ID); err == nil {
		for _, o := range os {
			owners[o.IncidentID] = o.DisplayName
		}
	}
	counts := map[int64]int{}
	if member {
		if cs, err := s.q.CountIncidentNotes(ctx, p.ID); err == nil {
			for _, c := range cs {
				counts[c.IncidentID] = int(c.Notes)
			}
		}
	}
	for i := range rows {
		rows[i].Href = incidentHref(ref, rows[i].ID)
		rows[i].Owner = owners[rows[i].ID]
		rows[i].Notes = counts[rows[i].ID]
	}
	by, err := s.issues.IncidentAuto(ctx, convProject(ref))
	if err != nil {
		s.logErr(r, err)
	}
	vm.AutoOn = by != uuid.Nil
	vm.CanAuto = u != nil && s.mayCommandQueue(ctx, p, *u) && s.authz.Can(ctx, actorOf(u), authz.ProjectSettings, authz.ProjectRes(p))
	vm.Rows = rows
	vm.Sum = summarize(rows)
	vm.Weeks = weeksOf(v, time.Now())
	if n := v.Stats.Incidents - len(rows); n > 0 {
		vm.Hidden = n
	}
	return vm, true
}

// ---------- página de un incidente ----------

func (s *Server) incidentPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	vm, ok := s.incidentPageVM(w, r, ref, u)
	if ok {
		s.render(w, r, http.StatusOK, vadmin.IncidentDetailPage(vm))
	}
}

func (s *Server) incidentPageVM(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (vadmin.IncidentPageVM, bool) {
	ctx := r.Context()
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.notFound(w, r)
		return vadmin.IncidentPageVM{}, false
	}
	idTxt := strconv.FormatInt(id, 10)
	pg, err := s.projectPage(ctx, ref, u, "incidentes", textos.OrgDIncidentNum.T(ctx, idTxt), vbase.Crumb{Label: textos.OrgDIncidents.T(ctx), Href: ref.Base() + "/incidentes"}, vbase.Crumb{Label: "#" + idTxt})
	if err != nil {
		s.jigdFail(w, r, err)
		return vadmin.IncidentPageVM{}, false
	}
	s.touch(ref)
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	p := ref.Project
	s.refreshInline(ctx, p, pg.Status.Tip)
	v, err := s.verifyFor(ctx, p)
	if err != nil {
		s.jigdFail(w, r, err)
		return vadmin.IncidentPageVM{}, false
	}
	nowMs := time.Now().UnixMilli()
	var row *vadmin.IncidentRow
	rows := incidentRows(v, nowMs)
	for i := range rows {
		if rows[i].ID == id {
			row = &rows[i]
		}
	}
	member := s.notesMember(ctx, p, u)
	vm := vadmin.IncidentPageVM{Page: pg, Anonymous: u == nil, NotesHidden: !member, Base: incidentHref(ref, id)}
	vm.CanWrite = u != nil && s.authz.Can(ctx, actorOf(u), authz.ProjectLand, authz.ProjectRes(p))
	total := 0
	if member {
		if n, err := s.q.CountNotesOfIncident(ctx, store.CountNotesOfIncidentParams{ProjectID: p.ID, IncidentID: id}); err == nil {
			total = int(n)
		}
		vm.NotePages = max(notePages(total), 1)
		vm.NotePage, _ = strconv.Atoi(r.URL.Query().Get("notas"))
		vm.NotePage = min(max(vm.NotePage, 1), vm.NotePages)
		notes, err := s.incidentNotes(ctx, p, id, vm.NotePage)
		if err != nil {
			s.logErr(r, err)
			vm.NotesFailed = true
		}
		vm.Notes = notes
		for i := range vm.Notes {
			vm.Notes[i].Mine = u != nil && vm.Notes[i].AuthorID == u.ID
		}
	}
	if row == nil {
		// jig solo conserva los últimos incidentes. Si aún hay notas, la página sigue existiendo para leerlas.
		if total == 0 {
			s.notFound(w, r)
			return vadmin.IncidentPageVM{}, false
		}
		vm.Gone = true
		vm.Row = vadmin.IncidentRow{ID: id, Ms: -1, Href: vm.Base}
		vm.CanWrite = false
		vm.Gaps = []string{textos.OrgDIncGone.T(ctx)}
		return vm, true
	}
	row.Href = vm.Base
	switch o, err := s.q.GetIncidentOwner(ctx, store.GetIncidentOwnerParams{ProjectID: p.ID, IncidentID: id}); {
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		s.logErr(r, err)
		vm.OwnerUnread = true
	case err == nil:
		vm.OwnerName, vm.Claimed = o.DisplayName, true
		vm.Stale = row.Open && incidentes.Caducada(o.RenewedAt.Time, time.Now())
		vm.CanRelease = row.Open && u != nil && vm.CanWrite && (o.UserID == u.ID || s.authz.Can(ctx, actorOf(u), authz.ProjectSettings, authz.ProjectRes(p)))
		row.Owner = o.DisplayName
	}
	vm.Row = *row
	if vm.Issue, err = s.issues.IncidentIssue(ctx, convProject(ref), id); err != nil {
		s.logErr(r, err)
	}
	vm.CanQueue = err == nil && row.Open && vm.Issue == 0 && u != nil && s.mayCommandQueue(ctx, p, *u)
	vm.CanClaim = row.Open && u != nil && !vm.OwnerUnread && (!vm.Claimed || vm.Stale) && vm.CanWrite
	openedMs := row.Opened.UnixMilli()
	closedMs := int64(0)
	if !row.Closed.IsZero() {
		closedMs = row.Closed.UnixMilli()
	}

	var evs []vadmin.TimelineEvt
	open := vadmin.TimelineEvt{Icon: "triangle-alert", Tone: "peligro", At: row.Opened, Key: openedMs, Title: textos.OrgDIncOpened.T(ctx), Detail: vadmin.IncidentReason(ctx, *row)}
	in := row.Data
	if in.Green > 0 {
		open.Detail += textos.OrgDIncLastGreen.T(ctx, in.Green)
		open.Links = append(open.Links, vadmin.TimelineLink{Label: "@" + strconv.FormatUint(in.Green, 10), Href: ref.Base() + "/cambio/" + strconv.FormatUint(in.Green, 10)})
	}
	evs = append(evs, open)
	vm.Summary, vm.FailedTests = in.Summary, in.Tests
	// Los sospechosos y el culpable, en una sola consulta.
	var txs []int64
	for _, tx := range in.Suspects {
		txs = append(txs, int64(tx))
	}
	if rs := in.Responsible; rs != nil {
		txs = append(txs, int64(rs.Tx))
	}
	records := map[uint64]store.TrunkIndex{}
	if len(txs) > 0 {
		rows, err := s.q.GetTrunkRecords(ctx, store.GetTrunkRecordsParams{ProjectID: p.ID, Txs: txs})
		if err != nil {
			s.logErr(r, err) // la página sale igual, sin lo de cada cambio
		}
		for _, rec := range rows {
			records[uint64(rec.Tx)] = rec
		}
	}
	for _, tx := range in.Suspects {
		sp := vbase.Suspect{Tx: tx}
		if rec, ok := records[tx]; ok {
			sp.Agent, sp.Motive, sp.Task, sp.At, sp.Known = rec.Agent, rec.Motive, rec.Task, rec.LandedAt.Time, true
		}
		vm.Suspects = append(vm.Suspects, sp)
	}
	if rs := in.Responsible; rs != nil {
		vm.Culprit = &vbase.Suspect{Tx: rs.Tx, Agent: rs.Agent, Motive: rs.Motive, Task: records[rs.Tx].Task, Known: true}
		// Revertir es lo de la página del cambio, con sus permisos y su confirmación (revertir.go).
		switch by, undone := pg.Status.Reverts[rs.Tx]; {
		case row.Open && undone:
			vm.UndoneBy = by
		case row.Open:
			vm.UndoHref = s.revertHref(r, ref, u, rs.Tx)
		}
	}
	if row.Open && vm.Culprit == nil {
		vm.SuspectUndo = map[uint64]string{}
		for _, sp := range vm.Suspects[:min(len(vm.Suspects), 5)] {
			if _, undone := pg.Status.Reverts[sp.Tx]; undone {
				continue
			}
			if href := s.revertHref(r, ref, u, sp.Tx); href != "" {
				vm.SuspectUndo[sp.Tx] = href
			}
		}
	}
	motives := motiveFields(vm.Suspects, func(sp *vbase.Suspect) *string { return &sp.Motive })
	if vm.Culprit != nil {
		motives = append(motives, &vm.Culprit.Motive)
	}
	s.titleMotives(ctx, p.ID, motives...)
	if len(vm.Suspects) > 0 {
		sp := vm.Suspects[0]
		evs = append(evs, vadmin.TimelineEvt{Icon: "search", Tone: "aviso", At: row.Opened, Key: openedMs, NoTime: true,
			Title:  textos.OrgDIncSuspects.T(ctx, len(vm.Suspects)),
			Detail: textos.OrgDIncMostLikely.T(ctx, sp.Tx, susDetail(ctx, sp)),
			Links:  []vadmin.TimelineLink{{Label: "@" + strconv.FormatUint(sp.Tx, 10), Href: ref.Base() + "/cambio/" + strconv.FormatUint(sp.Tx, 10)}}})
	}
	failed := uint64(0) // el @N cuyos fallos se listan: el culpable y, si no se señaló, el primer sospechoso
	switch {
	case vm.Culprit != nil:
		failed = vm.Culprit.Tx
	case len(in.Suspects) > 0:
		failed = in.Suspects[0]
	}
	if failed != 0 {
		if cov, err := s.coverageOf(ctx, p, failed); err == nil && len(cov.Failures) > 0 {
			vm.Failures, vm.FailuresOf = cov.Failures, failed
		}
	}

	// Reversión del incidente y su arreglo.
	if rv := row.Revert; rv != nil {
		rvm := vbase.RevertVM{Revert: *rv, At: time.UnixMilli(rv.TimeMs), Reapply: rv.Recover}
		if rv.Tx != 0 {
			rvm.FixTx = s.fixOf(ctx, p, rv.Tx)
		}
		s.titleMotives(ctx, p.ID, &rvm.Motive)
		vm.Revert, vm.FixTx = &rvm, rvm.FixTx
		revTx := strconv.FormatUint(rv.RevertTx, 10)
		ev := vadmin.TimelineEvt{Icon: "undo-2", Tone: "info", At: rvm.At, Key: rv.TimeMs, Title: textos.OrgDIncRevertedWith.T(ctx, revTx), NoTime: rv.TimeMs == 0,
			Links: []vadmin.TimelineLink{{Label: textos.OrgDIncRevertReport.T(ctx, revTx), Href: ref.Base() + "/cambio/" + revTx}}}
		if ev.NoTime {
			ev.Key = max(openedMs, closedMs-1)
		}
		if rv.Tx != 0 {
			tx := strconv.FormatUint(rv.Tx, 10)
			ev.Title = textos.OrgDIncRevertedOf.T(ctx, tx, revTx)
			ev.Detail = rv.Agent
			if rvm.Motive != "" {
				ev.Detail += ": " + rvm.Motive
			}
			if rv.Summary != "" {
				ev.Detail += ". " + rv.Summary
			}
			ev.Links = append(ev.Links, vadmin.TimelineLink{Label: textos.OrgDIncRevertedLink.T(ctx, tx), Href: ref.Base() + "/cambio/" + tx})
		}
		evs = append(evs, ev)
		if rvm.FixTx != 0 {
			// Sin hora conocida, el arreglo va tras la reversión y tras el cierre: lo habitual es que llegue cuando el tronco ya se recuperó.
			fix := vadmin.TimelineEvt{Icon: "check", Tone: "ok", At: rvm.At, Key: max(rv.TimeMs, closedMs) + 1, NoTime: true, Title: textos.OrgDIncFixedBy.T(ctx, strconv.FormatUint(rvm.FixTx, 10)),
				Links: []vadmin.TimelineLink{{Label: "@" + strconv.FormatUint(rvm.FixTx, 10), Href: ref.Base() + "/cambio/" + strconv.FormatUint(rvm.FixTx, 10)}}}
			if rec, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(rvm.FixTx)}); err == nil {
				fix.At, fix.Key, fix.NoTime = rec.LandedAt.Time, rec.LandedAt.Time.UnixMilli(), false
				s.titleMotives(ctx, p.ID, &rec.Motive)
				fix.Detail = rec.Agent + ": " + rec.Motive
			}
			evs = append(evs, fix)
		}
	}

	// Corridas del tramo.
	runs, source, kept := s.incidentRuns(ctx, ref, openedMs, closedMs, nowMs)
	evs = append(evs, runs...)
	if len(runs) == 0 {
		g := textos.OrgDIncNoRuns.T(ctx)
		if kept > 0 {
			g = textos.OrgDIncNoRunsLast.T(ctx, kept)
		}
		vm.Gaps = append(vm.Gaps, g)
	} else if source == "jighub" {
		vm.Gaps = append(vm.Gaps, textos.OrgDIncRunsFromHub.T(ctx))
	}

	// Cierre.
	switch {
	case row.Open:
		evs = append(evs, vadmin.TimelineEvt{Icon: "loader", Tone: "aviso", At: time.UnixMilli(nowMs), Key: nowMs, Title: textos.OrgDIncStillOpen.T(ctx, vadmin.IncidentDur(ctx, row.Length)), Detail: textos.OrgDIncStillLooking.T(ctx)})
	default:
		cl := vadmin.TimelineEvt{Icon: "circle-check", Tone: "ok", At: row.Closed, Key: closedMs, Title: textos.OrgDIncWasClosed.T(ctx)}
		if closedMs == 0 {
			cl.NoTime, cl.Key = true, math.MaxInt64-1
			cl.Detail = textos.OrgDIncNoCloseTime.T(ctx)
		}
		if d := row.Dismissed; d != nil {
			cl.Title, cl.Tone, cl.Icon = textos.OrgDIncWasDismissed.T(ctx), "info", "x"
			cl.Detail = d.Agent + ": " + d.Reason
		} else if row.ClosedBy != 0 {
			tx := strconv.FormatUint(row.ClosedBy, 10)
			cl.Title = textos.OrgDIncClosedWith.T(ctx, tx)
			cl.Links = []vadmin.TimelineLink{{Label: "@" + tx, Href: ref.Base() + "/cambio/" + tx}}
			if rec, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(row.ClosedBy)}); err == nil {
				s.titleMotives(ctx, p.ID, &rec.Motive)
				cl.Detail = strings.TrimSpace(rec.Agent + ": " + rec.Motive)
			}
		}
		evs = append(evs, cl)
	}
	sort.SliceStable(evs, func(i, j int) bool { return evs[i].Key < evs[j].Key })
	vm.Timeline = evs
	return vm, true
}

func susDetail(ctx context.Context, sp vbase.Suspect) string {
	if !sp.Known {
		return "."
	}
	return textos.OrgDIncSuspectBy.T(ctx, sp.Agent, sp.Motive)
}

// incidentRuns da las corridas que caen en el tramo del incidente como hitos. Primero las de jig; si jig ya no guarda esas,
// las que jighub vio (`verify_runs`, sin conteo de fallos). source dice de dónde salieron (jig o jighub); kept es cuántas guarda jig.
func (s *Server) incidentRuns(ctx context.Context, ref vbase.ProjectRef, openedMs, closedMs, nowMs int64) (evs []vadmin.TimelineEvt, source string, kept int) {
	p, base := ref.Project, ref.Base()
	from := openedMs - runSlackMs
	to := nowMs + runSlackMs
	if closedMs > 0 {
		to = closedMs + runSlackMs
	}
	rs, err := memo(s.cache, "runs:"+s.llave(ctx, p)+":incidentes", 3*time.Second, func() (jigd.Runs, error) { return s.jd.Runs(ctx, p.JigdProject, incRunsLimit, 0) })
	if err == nil {
		kept = rs.Kept
		for _, ru := range rs.Runs {
			if ru.FinishedMs < from || ru.FinishedMs > to {
				continue
			}
			evs = append(evs, runEvt(ctx, base, ru.OK, ru.Scope, ru.Tip, ru.FinishedMs, ru.FinishedMs-ru.StartedMs, ru.Counts.Fail, ru.Counts.Flaky))
		}
	}
	if len(evs) > 0 {
		return evs, "jig", kept
	}
	if saw, err := s.q.ListVerifyRuns(ctx, store.ListVerifyRunsParams{ProjectID: p.ID, Limit: 1000}); err == nil {
		for _, ru := range saw {
			if ru.RunMs < from || ru.RunMs > to {
				continue
			}
			evs = append(evs, runEvt(ctx, base, ru.Ok, ru.Scope, uint64(ru.Tip), ru.RunMs, ru.DurationMs, -1, 0))
		}
	}
	if len(evs) > 0 {
		return evs, "jighub", kept
	}
	return nil, "", kept
}

// runEvt es el hito de una corrida; fail < 0 es «no se sabe cuántas pruebas fallaron».
func runEvt(ctx context.Context, base string, ok bool, scope string, tip uint64, finishedMs, durMs int64, fail, flaky int) vadmin.TimelineEvt {
	e := vadmin.TimelineEvt{At: time.UnixMilli(finishedMs), Key: finishedMs}
	tx := strconv.FormatUint(tip, 10)
	e.Links = []vadmin.TimelineLink{{Label: "@" + tx, Href: base + "/cambio/" + tx}}
	if ok {
		e.Icon, e.Tone, e.Title = "circle-check", "ok", textos.OrgDIncRunGreen.T(ctx, tx)
	} else {
		e.Icon, e.Tone, e.Title = "circle-x", "peligro", textos.OrgDIncRunRed.T(ctx, tx)
	}
	d := incidentScope(ctx, scope)
	if durMs > 0 {
		d += " · " + vadmin.DurIn(ctx, vbase.FmtDur(durMs))
	}
	if fail > 0 {
		d += " · " + textos.OrgDIncFails.T(ctx, fail)
	}
	if flaky > 0 {
		d += " · " + textos.OrgDIncFlaky.T(ctx, flaky)
	}
	e.Detail = d
	return e
}

// incidentScope es vbase.ScopeTxt en el idioma de ctx.
func incidentScope(ctx context.Context, s string) string {
	switch s {
	case "full":
		return textos.OrgDScopeFull.T(ctx)
	case "affected":
		return textos.OrgDScopeAffected.T(ctx)
	case "narrow":
		return textos.OrgDScopeNarrow.T(ctx)
	case "receipt":
		return textos.OrgDScopeReceipt.T(ctx)
	case "unchanged":
		return textos.OrgDScopeUnchanged.T(ctx)
	}
	return s
}

// ---------- notas de postmortem ----------

func (s *Server) incidentNotes(ctx context.Context, p store.Project, id int64, page int) ([]vadmin.NoteVM, error) {
	rows, err := s.q.ListIncidentNotes(ctx, store.ListIncidentNotesParams{ProjectID: p.ID, IncidentID: id, MaxRows: notesPerPage, Skip: int32((page - 1) * notesPerPage)})
	if err != nil {
		return nil, err
	}
	out := make([]vadmin.NoteVM, 0, len(rows))
	for _, n := range rows {
		x := vadmin.NoteVM{ID: n.ID, At: n.CreatedAt.Time, Author: textos.OrgDDeletedPerson.T(ctx)}
		if n.AuthorID != nil {
			x.AuthorID = *n.AuthorID
		}
		if n.AuthorName != nil {
			x.Author = *n.AuthorName
		}
		if n.AuthorHandle != nil {
			x.Handle = *n.AuthorHandle
		}
		if html, err := md.Render(ctx, []byte(n.Body)); err == nil || errors.Is(err, md.ErrBusy) {
			x.HTML = html
		}
		out = append(out, x)
	}
	return out, nil
}

// notesPerPage es cuántas notas se pintan de una vez.
const notesPerPage = 50

func notePages(total int) int { return (total + notesPerPage - 1) / notesPerPage }

// deleteIncidentNote borra una nota propia y devuelve su espacio. Queda en la auditoría, sin el texto, en la misma
// transacción: no se borra sin que conste que hubo una nota.
func (s *Server) deleteIncidentNote(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	p := ref.Project
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	note, err2 := strconv.ParseInt(r.PathValue("nota"), 10, 64)
	if err != nil || err2 != nil || u == nil || !s.notesMember(ctx, p, u) {
		s.notFound(w, r)
		return
	}
	err = s.conv.DeleteWritten(ctx, p.ID, u.ID, func(ctx context.Context, q *store.Queries) (int, error) {
		n, err := q.DeleteIncidentNote(ctx, store.DeleteIncidentNoteParams{ID: note, ProjectID: p.ID, IncidentID: id, AuthorID: u.ID}) // Trunk vacío: la web es de principal
		if err != nil {
			return 0, err
		}
		return int(n), audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: "incident.note.delete", ResourceKind: "incident",
			ResourceID: p.Slug + "/" + strconv.FormatInt(id, 10), IP: clientIP(r),
			Detail: map[string]any{"proyecto": p.Slug, "incidente": id, "nota": note}}.By(authz.ActorOf(*u)))
	})
	if errors.Is(err, pgx.ErrNoRows) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.OrgDNoteCantDelete.T(ctx), textos.OrgDNoteNotDeleted.T(ctx))
		return
	}
	hechos.NotaDeIncidente(ctx, s.q, p, hechos.IncidentNoteDeleted, authz.ActorOf(*u), id, note)
	s.avisoSet(w, "ok", textos.OrgDNoteDeleted.T(ctx))
	http.Redirect(w, r, incidentHref(ref, id)+"#notas", http.StatusSeeOther)
}

// addIncidentNote guarda una nota de postmortem. No se editan, y cada nota lleva su autor y su hora.
func (s *Server) addIncidentNote(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	p := ref.Project
	if u == nil || !s.authz.Can(ctx, actorOf(u), authz.ProjectLand, authz.ProjectRes(p)) {
		s.fail(w, r, http.StatusForbidden, textos.OrgDNoteForbidden.T(ctx), textos.OrgDNoteNeedsWrite.T(ctx))
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		s.notFound(w, r)
		return
	}
	// Solo se escribe sobre un incidente que jig conoce: así nadie llena de notas un número inventado.
	v, err := s.verifyFor(ctx, p)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	known, closed := false, false
	for _, row := range incidentRows(v, time.Now().UnixMilli()) {
		if row.ID == id {
			known, closed = true, !row.Open
		}
	}
	if !known {
		s.notFound(w, r)
		return
	}
	body := strings.TrimSpace(r.PostFormValue("nota"))
	msg := ""
	switch n := utf8.RuneCountInString(body); {
	case n == 0:
		msg = textos.OrgDNoteEmpty.T(ctx)
	case n > noteMaxChars:
		msg = textos.OrgDNoteTooLong.T(ctx, noteMaxChars, n)
	}
	if msg != "" {
		vm, ok := s.incidentPageVM(w, r, ref, u)
		if !ok {
			return
		}
		vm.Draft, vm.DraftErr = body, msg
		s.render(w, r, http.StatusUnprocessableEntity, vadmin.IncidentDetailPage(vm))
		return
	}
	// La nota gasta el mismo cupo que un comentario y cuenta en el espacio del dueño.
	var n store.InsertIncidentNoteRow
	err = s.conv.WriteCharged(ctx, convActor(*u), p.ID, conv.WriteNote, len(body), func(ctx context.Context, q *store.Queries) (err error) {
		n, err = q.InsertIncidentNote(ctx, store.InsertIncidentNoteParams{ProjectID: p.ID, IncidentID: id, AuthorID: &u.ID, Body: body})
		return err
	})
	var over *accounts.Error
	if errors.As(err, &over) && (over.Kind == accounts.KindRate || over.Kind == accounts.KindConflict) {
		vm, ok := s.incidentPageVM(w, r, ref, u)
		if !ok {
			return
		}
		vm.Draft, vm.DraftErr = body, accounts.Mensaje(ctx, over)
		s.render(w, r, accounts.HTTPStatus(err), vadmin.IncidentDetailPage(vm))
		return
	}
	result := audit.OK
	if err != nil {
		result = audit.Failed
	}
	s.audit.Log(ctx, audit.Event{OrgID: &p.OrgID, Action: "incident.note", ResourceKind: "incident", ResourceID: p.Slug + "/" + strconv.FormatInt(id, 10), Result: result, IP: clientIP(r),
		Detail: map[string]any{"proyecto": p.Slug, "incidente": id}}.By(authz.ActorOf(*u)))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.OrgDNoteCantSave.T(ctx), accounts.Mensaje(ctx, err))
		return
	}
	hechos.NotaDeIncidente(ctx, s.q, p, hechos.IncidentNoteAdded, authz.ActorOf(*u), id, n.ID)
	// Escribir es señal de vida de quien lo tiene; si no es suyo, no hace nada.
	if err := s.q.RenewIncidentClaim(ctx, store.RenewIncidentClaimParams{ProjectID: p.ID, IncidentID: id, UserID: u.ID}); err != nil {
		slog.WarnContext(ctx, "incidente: nota sin renovar la toma", "proyecto", p.Slug, "error", err)
	}
	msg = textos.OrgDNoteSaved.T(ctx)
	if closed && s.keepClosingNote(context.WithoutCancel(ctx), convProject(ref), p, *u, id, body) {
		msg += textos.OrgDNoteAlsoForAgent.T(ctx)
	}
	s.avisoSet(w, "ok", msg)
	page := 1
	if total, err := s.q.CountNotesOfIncident(ctx, store.CountNotesOfIncidentParams{ProjectID: p.ID, IncidentID: id}); err == nil {
		page = notePages(int(total))
	}
	http.Redirect(w, r, vadmin.NotePageHref(incidentHref(ref, id), page)+"#nota-"+strconv.FormatInt(n.ID, 10), http.StatusSeeOther)
}

// ---------- ayudas de la plantilla ----------

// notesMember dice si quien mira es miembro del proyecto o de su organización (isMember, la única regla): solo ellos leen las notas
// de postmortem. Tener sesión no basta en un proyecto público.
func (s *Server) notesMember(ctx context.Context, p store.Project, u *store.User) bool {
	return s.isMember(ctx, p, u)
}
