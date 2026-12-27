package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/db"
	"jighub/internal/enclaro"
	"jighub/internal/idioma"
	"jighub/internal/incidentes"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vadmin"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

// fmtRotoIn es fmtRoto en el idioma de ctx.
func fmtRotoIn(ctx context.Context, ms int64, incidentes int) string {
	if incidentes == 0 {
		return textos.EntregaDNoIncidents.T(ctx)
	}
	return vadmin.DurIn(ctx, fmtRoto(ms, incidentes))
}

// fmtRoto es el tiempo roto que se enseña: sin ningún incidente no hay duración que redondear a «menos de 1 s».
func fmtRoto(ms int64, incidentes int) string {
	if incidentes == 0 {
		return textos.EntregaDNoIncidents.En(idioma.ES)
	}
	return vbase.FmtDur(ms)
}

func (s *Server) verify(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	vm, ok := s.verifyVM(w, r, ref, u)
	if ok {
		s.render(w, r, http.StatusOK, vcuentas.VerifyPage(vm))
	}
}

func (s *Server) verifyFragment(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	vm, ok := s.verifyVM(w, r, ref, u)
	if ok {
		s.fragment(w, r, http.StatusOK, vcuentas.VerifyLive(vm))
	}
}

// fixOf devuelve el @N que arregla a tx (enlace entrante `fixes`), con ttl corto porque los enlaces entrantes se añaden después.
func (s *Server) fixOf(ctx context.Context, p store.Project, tx uint64) uint64 {
	fix, _ := memo(s.cache, fmt.Sprintf("fix:%s:%d", s.llave(ctx, p), tx), 20*time.Second, func() (uint64, error) {
		sh, err := s.jd.Show(ctx, p.JigdProject, tx)
		if err != nil {
			return 0, err
		}
		for _, l := range sh.LinkSet.In {
			if l.Kind == "fixes" {
				return l.Tx, nil
			}
		}
		return 0, nil
	})
	return fix
}

func (s *Server) verifyVM(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) (vcuentas.VerifyVM, bool) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "verificacion", textos.EntregaDVerification.T(r.Context()), vbase.Crumb{Label: textos.EntregaDVerification.T(r.Context())})
	if err != nil {
		s.jigdFail(w, r, err)
		return vcuentas.VerifyVM{}, false
	}
	s.touch(ref)
	p := ref.Project
	v, err := memo(s.cache, "verifyfull:"+s.llave(ctx, p), 3*time.Second, func() (jigd.VerifyFull, error) { return s.jd.VerifyFull(ctx, p.JigdProject) })
	if err != nil {
		s.jigdFail(w, r, err)
		return vcuentas.VerifyVM{}, false
	}
	vm := vcuentas.VerifyVM{Page: pg, Mode: v.Mode}
	if on, since, _ := v.Running(); on {
		vm.Running = true
		if since > 0 {
			vm.RunSince = time.UnixMilli(since)
		}
	}
	if v.LastRun != nil {
		vm.LastRun = &vcuentas.RunVM{At: time.UnixMilli(v.LastRun.TimeMs), OK: v.LastRun.OK, Scope: v.LastRun.Scope, Tip: v.LastRun.Tip, Duration: vadmin.DurIn(ctx, vbase.FmtDur(v.LastRun.DurationMs))}
	}
	actor := actorOf(u)
	vm.CanCancel = u != nil && s.authz.Can(ctx, actor, authz.ProjectSettings, authz.ProjectRes(p))
	member := u != nil && s.authz.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p))
	var green, full uint64
	if v.Green != nil {
		green = v.Green.Tx
	}
	if v.GreenFull != nil {
		full = v.GreenFull.Tx
	}
	if r := vm.LastRun; r != nil && !r.OK && !community.RedStands(r.OK, r.Tip, green) {
		r.Superseded = true
	}
	// Lo que no depende de lo demás, en una ida. Lo declarado solo se descuenta en el tronco principal.
	unverified, unfull := v.Unverified, v.Unfull
	reads := []func(context.Context) error{
		func(ctx context.Context) error { vm.Cancel = s.cancelNote(ctx, p, vm, member); return nil },
	}
	if jigd.TrunkOf(ctx) == "" {
		reads = append(reads,
			func(ctx context.Context) error {
				unverified, _ = s.undeclaredPending(ctx, p.ID, v.Tip, max(green, full), v.Unverified)
				return nil
			},
			func(ctx context.Context) error {
				unfull, _ = s.undeclaredPending(ctx, p.ID, v.Tip, full, v.Unfull)
				return nil
			})
	}
	_ = db.Juntas(ctx, reads...)
	v.Unverified, v.Unfull = unverified, unfull
	vm.Verify = v
	vm.Outcome = r.URL.Query().Get("corrida")
	if v.Green != nil {
		vm.GreenAge = time.UnixMilli(v.Green.TimeMs)
	}
	incidents := v.Stats.Incidents
	if v.Incident != nil {
		incidents = max(incidents, 1)
	}
	vm.BrokenTot = fmtRotoIn(ctx, brokenMs(v, time.Now().UnixMilli()), int(incidents))
	if v.Stats.Runs > 0 {
		vm.Quality = textos.EntregaDGreenRuns.T(ctx, v.Stats.GreenRuns, v.Stats.Runs)
	}
	s.refreshInline(ctx, p, pg.Status.Tip)
	// El tronco de los sospechosos y de lo retenido, de una vez: son tantos como cambios haya en duda. Si no se lee, salen sin él.
	var doubted []int64
	if v.Incident != nil {
		for _, tx := range v.Incident.Suspects {
			doubted = append(doubted, int64(tx))
		}
	}
	for _, h := range v.Held {
		doubted = append(doubted, int64(h.Tx))
	}
	records := map[uint64]store.TrunkIndex{}
	var owner store.GetIncidentOwnerRow
	var noOwner error
	reads = []func(context.Context) error{func(ctx context.Context) error {
		if len(doubted) == 0 {
			return nil
		}
		rows, _ := s.q.GetTrunkRecords(ctx, store.GetTrunkRecordsParams{ProjectID: p.ID, Txs: doubted})
		for _, rec := range rows {
			records[uint64(rec.Tx)] = rec
		}
		return nil
	}}
	if in := v.Incident; in != nil {
		reads = append(reads, func(ctx context.Context) error {
			owner, noOwner = s.q.GetIncidentOwner(ctx, store.GetIncidentOwnerParams{ProjectID: p.ID, IncidentID: in.ID})
			return nil
		})
	}
	_ = db.Juntas(ctx, reads...)
	if in := v.Incident; in != nil {
		iv := &vcuentas.IncidentVM{Incident: *in, Opened: time.UnixMilli(in.OpenedMs), Broken: vadmin.DurIn(ctx, vbase.FmtDur(time.Now().UnixMilli()-in.OpenedMs))}
		for _, tx := range in.Suspects {
			sp := vbase.Suspect{Tx: tx}
			if rec, ok := records[tx]; ok {
				sp.Agent, sp.Motive, sp.At, sp.Known = rec.Agent, rec.Motive, rec.LandedAt.Time, true
			}
			iv.Suspects = append(iv.Suspects, sp)
		}
		if rs := in.Responsible; rs != nil {
			iv.Culprit = &vbase.Suspect{Tx: rs.Tx, Agent: rs.Agent, Motive: rs.Motive, Known: true}
		}
		switch o, err := owner, noOwner; {
		case err == nil:
			iv.OwnerName, iv.Claimed = o.DisplayName, true
			iv.Stale = incidentes.Caducada(o.RenewedAt.Time, time.Now())
		case !errors.Is(err, pgx.ErrNoRows):
			s.logErr(r, err)
			iv.OwnerUnread = true
		}
		if len(in.Suspects) > 0 {
			if cov, err := memo(s.cache, fmt.Sprintf("tests:%s:%d", s.llave(ctx, p), in.Suspects[0]), 10*time.Second, func() (jigd.Coverage, error) { return s.jd.Tests(ctx, p.JigdProject, in.Suspects[0]) }); err == nil {
				iv.Fails = cov.Failures
			}
		}
		iv.Fails = vcuentas.Failures(in.Tests, iv.Fails)
		iv.CanClaim = u != nil && !iv.OwnerUnread && (!iv.Claimed || iv.Stale) && s.authz.Can(ctx, actorOf(u), authz.ProjectLand, authz.ProjectRes(p))
		vm.Incident = iv
	}
	canAct := u != nil && s.authz.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p))
	for _, h := range v.Held {
		x := vcuentas.RetenidoVM{Held: h, At: time.UnixMilli(h.TimeMs), CanAct: canAct}
		x.Back = enclaro.VolvioIn(r.Context(), h.RevertedBy, h.BackBy, h.BackPaths, func(s string) string { s, _ = issues.VisibleLine(s); return s })
		if x.Back == "" {
			x.RevertHref = s.revertHref(r, ref, u, h.Tx)
		}
		if rec, ok := records[h.Tx]; ok {
			x.Motive = rec.Motive
		}
		vm.Held = append(vm.Held, x)
	}
	for _, rv := range v.Reverts {
		x := vbase.RevertVM{Revert: rv, At: time.UnixMilli(rv.TimeMs), Reapply: rv.Recover}
		x.FixTx = s.fixOf(ctx, p, rv.Tx)
		x.Chain = textos.EntregaDRevertedBy.T(ctx, rv.Tx, rv.RevertTx)
		if x.FixTx != 0 {
			x.Chain += textos.EntregaDFixedBy.T(ctx, x.FixTx)
		}
		vm.Reverts = append(vm.Reverts, x)
	}
	motives := motiveFields(vm.Reverts, func(r *vbase.RevertVM) *string { return &r.Motive })
	motives = append(motives, motiveFields(vm.Held, func(h *vcuentas.RetenidoVM) *string { return &h.Motive })...)
	if iv := vm.Incident; iv != nil {
		motives = append(motives, motiveFields(iv.Suspects, func(sp *vbase.Suspect) *string { return &sp.Motive })...)
		if iv.Culprit != nil {
			motives = append(motives, &iv.Culprit.Motive)
		}
	}
	s.titleMotives(ctx, p.ID, motives...)
	before, _ := strconv.ParseUint(r.URL.Query().Get("antes"), 10, 64)
	rs, err := memo(s.cache, fmt.Sprintf("runs:%s:%d", s.llave(ctx, p), before), 3*time.Second, func() (jigd.Runs, error) { return s.jd.Runs(ctx, p.JigdProject, 12, before) })
	if err != nil {
		s.logErr(r, err)
		vm.RunsUnread = true
	} else {
		for _, ru := range rs.Runs {
			vm.Runs = append(vm.Runs, vcuentas.RunVM{ID: ru.RunID, At: time.UnixMilli(ru.FinishedMs), OK: ru.OK, Scope: ru.Scope, Tip: ru.Tip, Duration: vadmin.DurIn(ctx, vbase.FmtDur(ru.FinishedMs-ru.StartedMs)),
				From: ru.Covers.From, To: ru.Covers.To, Fail: ru.Counts.Fail, Flaky: ru.Counts.Flaky})
		}
		vm.RunsKept = rs.Kept
		if rs.NextBefore != nil {
			vm.RunsOlder = ref.Base() + "/verificacion?antes=" + strconv.FormatUint(*rs.NextBefore, 10)
		}
	}
	for _, h := range v.History {
		pi := vcuentas.PastIncident{ID: h.ID, Reason: vcuentas.ReasonLabel(h.Reason), Opened: time.UnixMilli(h.OpenedMs)}
		if h.ClosedMs > 0 {
			pi.Length = vadmin.DurIn(ctx, vbase.FmtDur(h.ClosedMs-h.OpenedMs))
		}
		if h.ClosedBy != nil {
			pi.ClosedBy = *h.ClosedBy
		}
		vm.Past = append(vm.Past, pi)
	}
	for _, t := range v.TestHistory {
		vm.Tests = append(vm.Tests, vbase.TestRow{Name: t.Test, Fails: t.Fails, Flaky: t.FlakyPasses, Unstable: t.Unstable, Streak: t.Consecutive, Last: time.UnixMilli(t.LastMs)})
	}
	return vm, true
}

// brokenMs es el tiempo roto total, contando lo que lleva el incidente abierto.
func brokenMs(v jigd.VerifyFull, now int64) int64 {
	var ms int64
	if v.Incident != nil {
		ms = now - v.Incident.OpenedMs
		for _, h := range v.History {
			if h.ID != v.Incident.ID && h.ClosedMs > h.OpenedMs {
				ms += h.ClosedMs - h.OpenedMs
			}
		}
	}
	return max(ms, v.Stats.MsBrokenTotal)
}

// incidentClaimed cierra el aviso «sin dueño»: alguien, por la web o por la API, lo tomó.
func (s *Server) incidentClaimed(ctx context.Context, p store.Project, id int64) {
	if s.vivo.hub != nil {
		subject := "incidente " + strconv.FormatInt(id, 10)
		// El de otro tronco lleva su asunto (internal/live, trunkSubject).
		if trunk := jigd.TrunkOf(ctx); trunk != "" {
			subject += " en " + trunk
		}
		s.vivo.hub.Resolve(ctx, p, "incidente", subject)
	}
}

// claimIncident deja al usuario como dueño del incidente abierto. Es de jighub (no de jig): quien lo toma deja de verlo como «sin dueño».
func (s *Server) claimIncident(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil || !s.authz.Can(ctx, actorOf(u), authz.ProjectLand, authz.ProjectRes(ref.Project)) {
		s.fail(w, r, http.StatusForbidden, textos.EntregaDCantClaim.T(r.Context()), textos.EntregaDNeedWriter.T(r.Context()))
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.notFound(w, r)
		return
	}
	v, err := s.verifyFor(ctx, ref.Project)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	rows := incidentRows(v, time.Now().UnixMilli())
	i := slices.IndexFunc(rows, func(row vadmin.IncidentRow) bool { return row.ID == id })
	if i < 0 {
		s.notFound(w, r)
		return
	}
	if !rows[i].Open {
		s.failKept(w, r, incidentHref(ref, id), http.StatusConflict, textos.EntregaDIncidentClosed.T(r.Context()), textos.EntregaDNothingToClaim.T(r.Context()))
		return
	}
	_, _, err = incidentes.Tomar(ctx, s.q, ref.Project.ID, id, u.ID, "", time.Now())
	var taken *incidentes.Tomado
	switch {
	case errors.As(err, &taken):
		s.failKept(w, r, incidentHref(ref, id), http.StatusConflict, textos.EntregaDTakenByOther.T(r.Context()), taken.Mensaje(r.Context()))
		return
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaDClaimFailed.T(r.Context()), err.Error())
		return
	}
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Project.OrgID, Action: "incident.claim", ResourceKind: "incident", ResourceID: ref.Project.Slug + "/" + strconv.FormatInt(id, 10), IP: clientIP(r),
		Detail: map[string]any{"proyecto": ref.Project.Slug, "incidente": id}}.By(authz.ActorOf(*u)))
	s.incidentClaimed(ctx, ref.Project, id)
	if _, ok := desdeInicio(r); ok { // en la página del incidente se ve; en Inicio hay que decirlo
		s.avisoSet(w, "ok", textos.EsperaTomasteIncidente.T(ctx, id))
	}
	if r.PostFormValue("volver") == "incidente" {
		http.Redirect(w, r, incidentHref(ref, id), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, ref.Base()+"/verificacion", http.StatusSeeOther)
}

// releaseIncident suelta la toma: la propia o, quien gestiona el proyecto, la de otro.
func (s *Server) releaseIncident(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	p := ref.Project
	if u == nil || !s.authz.Can(ctx, actorOf(u), authz.ProjectLand, authz.ProjectRes(p)) {
		s.fail(w, r, http.StatusForbidden, textos.EntregaDCantRelease.T(r.Context()), textos.EntregaDNeedWriter.T(r.Context()))
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		s.notFound(w, r)
		return
	}
	o, err := s.q.GetIncidentOwner(ctx, store.GetIncidentOwnerParams{ProjectID: p.ID, IncidentID: id})
	if errors.Is(err, pgx.ErrNoRows) {
		http.Redirect(w, r, incidentHref(ref, id), http.StatusSeeOther)
		return
	}
	if err == nil && o.UserID != u.ID && !s.authz.Can(ctx, actorOf(u), authz.ProjectSettings, authz.ProjectRes(p)) {
		s.fail(w, r, http.StatusForbidden, textos.EntregaDCantRelease.T(r.Context()), textos.EntregaDOwnerOrManager.T(r.Context()))
		return
	}
	if err == nil {
		_, err = s.q.ReleaseIncidentClaim(ctx, store.ReleaseIncidentClaimParams{ProjectID: p.ID, IncidentID: id, UserID: o.UserID})
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, textos.EntregaDReleaseFailed.T(r.Context()), err.Error())
		return
	}
	s.audit.Log(ctx, audit.Event{OrgID: &p.OrgID, Action: "incident.release", ResourceKind: "incident", ResourceID: p.Slug + "/" + strconv.FormatInt(id, 10), IP: clientIP(r),
		Detail: map[string]any{"proyecto": p.Slug, "incidente": id, "de": o.Handle}}.By(authz.ActorOf(*u)))
	http.Redirect(w, r, incidentHref(ref, id), http.StatusSeeOther)
}
