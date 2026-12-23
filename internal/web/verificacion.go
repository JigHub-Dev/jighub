package web

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/incidentes"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// Suspect es un cambio al que el verificador mira como posible culpable de un incidente abierto.
type Suspect struct {
	Tx     uint64
	Agent  string
	Motive string
	At     time.Time
	Known  bool
}

// IncidentVM es el incidente abierto.
type IncidentVM struct {
	jigd.Incident
	Opened    time.Time
	Broken    string // tiempo roto hasta ahora
	Suspects  []Suspect
	Culprit   *Suspect
	Fails     []jigd.TestFailure // pruebas rotas, con archivo y línea si el proyecto los configura
	OwnerName string
	CanClaim  bool
	Claimed   bool
	// Stale: quien lo tiene lleva el plazo sin señales y se puede relevar.
	Stale bool
}

// RetenidoVM es un cambio retenido (jigd.Held): sospechoso sin confirmar, que el servidor no revierte.
type RetenidoVM struct {
	jigd.Held
	At         time.Time
	Motive     string
	CanAct     bool
	RevertHref string // vacío si aquí no se puede revertir desde la web
}

// Why dice por qué quedó retenido, según lo que dijo jig.
func (h RetenidoVM) Why() string {
	said := strings.Join(h.Said, "\n")
	switch {
	case strings.Contains(said, "solo cambia jig.toml"):
		return "Solo cambia las reglas del proyecto (jig.toml), y eso el servidor no lo deshace por su cuenta."
	case strings.Contains(said, "no lo confirma"):
		return "Una segunda ejecución de las pruebas no le dio la razón a la primera, así que el servidor no revierte."
	}
	why := "Solo un runner ha dicho que este cambio rompe las pruebas y ningún otro lo ha confirmado, así que el servidor no revierte. Para que revierta solo hace falta un segundo runner con otra clave."
	if strings.Contains(said, "comparten responsable") {
		return why + " Los que hay son del mismo responsable y cuentan como uno, salvo que la instalación lleve trust_own_org_runners."
	}
	return why + " Si los dos son del mismo responsable, la instalación tiene que llevar además trust_own_org_runners."
}

// State dice cómo está el verde respecto al cambio.
func (h RetenidoVM) State() string {
	switch {
	case h.StillRed:
		return fmt.Sprintf("El verde no avanza más allá mientras las pruebas sigan en rojo por @%d, y una rotura nueva quedaría tapada.", h.Tx)
	case h.Green != nil:
		return fmt.Sprintf("Las pruebas ya pasan en @%d, pero nadie ha cerrado la sospecha.", *h.Green)
	}
	return ""
}

// RevertVM es una reversión con su cadena: el cambio, la reversión y, si ya existe, el arreglo.
type RevertVM struct {
	jigd.Revert
	At      time.Time
	FixTx   uint64 // @N que arregla el revertido (enlace `fixes`), 0 si todavía no
	Chain   string
	Reapply string
}

// RunVM es una corrida del verificador.
type RunVM struct {
	ID       uint64
	At       time.Time
	OK       bool
	Scope    string
	Tip      uint64
	Duration string
	From, To uint64 // cambios que cubrió (los posteriores a la última corrida que pasó, hasta la suya)
	Fail     int
	Flaky    int
}

func scopeTxt(s string) string {
	switch s {
	case "full":
		return "completa"
	case "affected":
		return "solo lo afectado"
	case "narrow":
		return "estrecha"
	case "receipt":
		return "comprobante guardado"
	case "unchanged":
		return "árbol ya probado"
	}
	return s
}

// PastIncident es un incidente cerrado.
type PastIncident struct {
	ID       int64
	Reason   string
	Opened   time.Time
	Length   string
	ClosedBy uint64
}

// TestRow es una prueba que falló alguna vez.
type TestRow struct {
	Name     string
	Fails    int
	Flaky    int
	Unstable bool
	Streak   int
	Last     time.Time
}

// VerifyVM es el dato de la pantalla Verificación.
type VerifyVM struct {
	Page
	Verify    jigd.VerifyFull
	Mode      string
	Running   bool
	CanCancel bool
	Cancel    *CancelNote
	Outcome   string // ?corrida= tras cancelar: "cancelada" o "nada"
	RunSince  time.Time
	LastRun   *RunVM
	GreenAge  time.Time
	Incident  *IncidentVM
	Held      []RetenidoVM
	Reverts   []RevertVM
	Runs      []RunVM
	Past      []PastIncident
	Tests     []TestRow
	BrokenTot string
	Quality   string // «6 de 7 corridas en verde»
	RunsKept  int
	RunsOlder string // enlace a las corridas anteriores
}

func fmtDur(ms int64) string {
	d := time.Duration(ms) * time.Millisecond
	switch {
	case d < time.Second:
		return "menos de 1 s"
	case d < time.Minute:
		return fmt.Sprintf("%d s", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%d min", int(d.Minutes()))
	case d < 48*time.Hour:
		h, m := int(d.Hours()), int(d.Minutes())%60
		if m == 0 {
			return fmt.Sprintf("%d h", h)
		}
		return fmt.Sprintf("%d h %d min", h, m)
	}
	return fmt.Sprintf("%d días", int(d.Hours()/24))
}

// fmtRoto es el tiempo roto que se enseña: sin ningún incidente no hay duración que redondear a «menos de 1 s».
func fmtRoto(ms int64, incidentes int) string {
	if incidentes == 0 {
		return "Sin incidentes"
	}
	return fmtDur(ms)
}

func (s *Server) verify(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	vm, ok := s.verifyVM(w, r, ref, u)
	if ok {
		s.render(w, r, http.StatusOK, verifyPage(vm))
	}
}

func (s *Server) verifyFragment(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	vm, ok := s.verifyVM(w, r, ref, u)
	if ok {
		s.render(w, r, http.StatusOK, verifyLive(vm))
	}
}

// fixOf devuelve el @N que arregla a tx (enlace entrante `fixes`), con ttl corto porque los enlaces entrantes se añaden después.
func (s *Server) fixOf(ctx context.Context, p store.Project, tx uint64) uint64 {
	fix, _ := memo(s.cache, fmt.Sprintf("fix:%s:%d", jigKey(p), tx), 20*time.Second, func() (uint64, error) {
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

func (s *Server) verifyVM(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) (VerifyVM, bool) {
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "verificacion", "Verificación", Crumb{Label: "Verificación"})
	if err != nil {
		s.jigdFail(w, r, err)
		return VerifyVM{}, false
	}
	s.touch(ref)
	p := ref.Project
	v, err := memo(s.cache, "verifyfull:"+jigKey(p), 3*time.Second, func() (jigd.VerifyFull, error) { return s.jd.VerifyFull(ctx, p.JigdProject) })
	if err != nil {
		s.jigdFail(w, r, err)
		return VerifyVM{}, false
	}
	vm := VerifyVM{Page: pg, Verify: v, Mode: v.Mode}
	if on, since, _ := v.Running(); on {
		vm.Running = true
		if since > 0 {
			vm.RunSince = time.UnixMilli(since)
		}
	}
	if v.LastRun != nil {
		vm.LastRun = &RunVM{At: time.UnixMilli(v.LastRun.TimeMs), OK: v.LastRun.OK, Scope: v.LastRun.Scope, Tip: v.LastRun.Tip, Duration: fmtDur(v.LastRun.DurationMs)}
	}
	actor := actorOf(u)
	vm.CanCancel = u != nil && s.authz.Can(ctx, actor, authz.ProjectSettings, authz.ProjectRes(p))
	vm.Cancel = s.cancelNote(ctx, p, vm, u != nil && s.authz.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p)))
	vm.Outcome = r.URL.Query().Get("corrida")
	if v.Green != nil {
		vm.GreenAge = time.UnixMilli(v.Green.TimeMs)
	}
	incidents := v.Stats.Incidents
	if v.Incident != nil {
		incidents = max(incidents, 1)
	}
	vm.BrokenTot = fmtRoto(brokenMs(v, time.Now().UnixMilli()), int(incidents))
	if v.Stats.Runs > 0 {
		vm.Quality = fmt.Sprintf("%d de %d corridas en verde", v.Stats.GreenRuns, v.Stats.Runs)
	}
	s.refreshInline(ctx, p, pg.Status.Tip)
	if in := v.Incident; in != nil {
		iv := &IncidentVM{Incident: *in, Opened: time.UnixMilli(in.OpenedMs), Broken: fmtDur(time.Now().UnixMilli() - in.OpenedMs)}
		for _, tx := range in.Suspects {
			sp := Suspect{Tx: tx}
			if rec, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(tx)}); err == nil {
				sp.Agent, sp.Motive, sp.At, sp.Known = rec.Agent, rec.Motive, rec.LandedAt.Time, true
			}
			iv.Suspects = append(iv.Suspects, sp)
		}
		if rs := in.Responsible; rs != nil {
			iv.Culprit = &Suspect{Tx: rs.Tx, Agent: rs.Agent, Motive: rs.Motive, Known: true}
		}
		if o, err := s.q.GetIncidentOwner(ctx, store.GetIncidentOwnerParams{ProjectID: p.ID, IncidentID: in.ID}); err == nil {
			iv.OwnerName, iv.Claimed = o.DisplayName, true
			iv.Stale = incidentes.Caducada(o.RenewedAt.Time, time.Now())
		}
		if len(in.Suspects) > 0 {
			if cov, err := memo(s.cache, fmt.Sprintf("tests:%s:%d", jigKey(p), in.Suspects[0]), 10*time.Second, func() (jigd.Coverage, error) { return s.jd.Tests(ctx, p.JigdProject, in.Suspects[0]) }); err == nil {
				iv.Fails = cov.Failures
			}
		}
		iv.Fails = failures(in.Tests, iv.Fails)
		iv.CanClaim = u != nil && (!iv.Claimed || iv.Stale) && s.authz.Can(ctx, actorOf(u), authz.ProjectLand, authz.ProjectRes(p))
		vm.Incident = iv
	}
	canAct := u != nil && s.authz.Can(ctx, actor, authz.ProjectLand, authz.ProjectRes(p))
	for _, h := range v.Held {
		x := RetenidoVM{Held: h, At: time.UnixMilli(h.TimeMs), CanAct: canAct, RevertHref: s.revertHref(r, ref, u, h.Tx)}
		if rec, err := s.q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(h.Tx)}); err == nil {
			x.Motive = rec.Motive
		}
		vm.Held = append(vm.Held, x)
	}
	for _, rv := range v.Reverts {
		x := RevertVM{Revert: rv, At: time.UnixMilli(rv.TimeMs), Reapply: rv.Recover}
		x.FixTx = s.fixOf(ctx, p, rv.Tx)
		x.Chain = fmt.Sprintf("@%d → revertido por @%d", rv.Tx, rv.RevertTx)
		if x.FixTx != 0 {
			x.Chain += fmt.Sprintf(" → arreglado por @%d", x.FixTx)
		}
		vm.Reverts = append(vm.Reverts, x)
	}
	motives := motiveFields(vm.Reverts, func(r *RevertVM) *string { return &r.Motive })
	motives = append(motives, motiveFields(vm.Held, func(h *RetenidoVM) *string { return &h.Motive })...)
	if iv := vm.Incident; iv != nil {
		motives = append(motives, motiveFields(iv.Suspects, func(sp *Suspect) *string { return &sp.Motive })...)
		if iv.Culprit != nil {
			motives = append(motives, &iv.Culprit.Motive)
		}
	}
	s.titleMotives(ctx, p.ID, motives...)
	before, _ := strconv.ParseUint(r.URL.Query().Get("antes"), 10, 64)
	if rs, err := memo(s.cache, fmt.Sprintf("runs:%s:%d", jigKey(p), before), 3*time.Second, func() (jigd.Runs, error) { return s.jd.Runs(ctx, p.JigdProject, 12, before) }); err == nil {
		for _, ru := range rs.Runs {
			vm.Runs = append(vm.Runs, RunVM{ID: ru.RunID, At: time.UnixMilli(ru.FinishedMs), OK: ru.OK, Scope: ru.Scope, Tip: ru.Tip, Duration: fmtDur(ru.FinishedMs - ru.StartedMs),
				From: ru.Covers.From, To: ru.Covers.To, Fail: ru.Counts.Fail, Flaky: ru.Counts.Flaky})
		}
		vm.RunsKept = rs.Kept
		if rs.NextBefore != nil {
			vm.RunsOlder = ref.Base() + "/verificacion?antes=" + strconv.FormatUint(*rs.NextBefore, 10)
		}
	}
	for _, h := range v.History {
		pi := PastIncident{ID: h.ID, Reason: reasonLabel(h.Reason), Opened: time.UnixMilli(h.OpenedMs)}
		if h.ClosedMs > 0 {
			pi.Length = fmtDur(h.ClosedMs - h.OpenedMs)
		}
		if h.ClosedBy != nil {
			pi.ClosedBy = *h.ClosedBy
		}
		vm.Past = append(vm.Past, pi)
	}
	for _, t := range v.TestHistory {
		vm.Tests = append(vm.Tests, TestRow{Name: t.Test, Fails: t.Fails, Flaky: t.FlakyPasses, Unstable: t.Unstable, Streak: t.Consecutive, Last: time.UnixMilli(t.LastMs)})
	}
	return vm, true
}

// reasonLabel dice en una frase por qué jig abrió el incidente.
func reasonLabel(r string) string { return incidentes.Razon(r) }

const (
	failsShown    = 5
	suspectsShown = 3
)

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

// Explain cuenta qué pasó: un incidente es justo el caso en que el servidor no puede arreglarlo solo.
func (in IncidentVM) Explain() string {
	why := reasonLabel(in.Reason)
	return strings.ToUpper(why[:1]) + why[1:] + ", así que el servidor no revierte nada por su cuenta. El incidente se cierra con la primera corrida en verde."
}

// ShowSummary: el resumen de jig suele ser «prueba y 19 más», que la lista ya cuenta; se enseña cuando dice algo más.
func (in IncidentVM) ShowSummary() bool {
	for _, f := range in.Fails {
		if strings.HasPrefix(in.Summary, f.Test+" y ") || in.Summary == f.Test {
			return false
		}
	}
	return in.Summary != ""
}

// NextRun dice si alguien va a volver a probar: en modo manual, sin nadie que lo pida, el incidente no se cierra.
func (vm VerifyVM) NextRun(folders bool) string {
	switch {
	case vm.Running:
		return "Ahora hay una corrida en marcha: si sale en verde, se cierra solo."
	case vm.Mode == "manual" && folders:
		return "El verificador está en modo manual y no hay ninguna corrida en marcha: alguien tiene que pedirla con «jig verify --now»."
	case vm.Mode == "manual":
		return "El verificador está en modo manual y no hay ninguna corrida en marcha: alguien tiene que pedirla."
	}
	return "El servidor vuelve a probar por su cuenta."
}

// failures junta las pruebas que jig da por rotas con el archivo y la línea que la cobertura conozca.
func failures(tests []string, seen []jigd.TestFailure) []jigd.TestFailure {
	if len(tests) == 0 {
		return seen
	}
	out := make([]jigd.TestFailure, 0, len(tests))
	for _, t := range tests {
		f := jigd.TestFailure{Test: t}
		for _, s := range seen {
			if s.Test == t || strings.HasSuffix(t, "::"+s.Test) {
				f.File, f.Line, f.Flaky = s.File, s.Line, s.Flaky
				break
			}
		}
		out = append(out, f)
	}
	return out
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
func (s *Server) claimIncident(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil || !s.authz.Can(ctx, actorOf(u), authz.ProjectLand, authz.ProjectRes(ref.Project)) {
		s.fail(w, r, http.StatusForbidden, "No puedes tomar este incidente", "Hace falta ser miembro del proyecto con permiso de escritura.")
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
	i := slices.IndexFunc(rows, func(row IncidentRow) bool { return row.ID == id })
	if i < 0 {
		s.notFound(w, r)
		return
	}
	if !rows[i].Open {
		s.fail(w, r, http.StatusConflict, "Ese incidente ya está cerrado", "No hay nada que tomar.")
		return
	}
	_, _, err = incidentes.Tomar(ctx, s.q, ref.Project.ID, id, u.ID, "", time.Now())
	var taken *incidentes.Tomado
	switch {
	case errors.As(err, &taken):
		s.fail(w, r, http.StatusConflict, "Ya lo tiene otro", taken.Error())
		return
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, "No pudimos guardar que tomas el incidente", err.Error())
		return
	}
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Project.OrgID, Action: "incident.claim", ResourceKind: "incident", ResourceID: ref.Project.Slug + "/" + strconv.FormatInt(id, 10), IP: clientIP(r),
		Detail: map[string]any{"proyecto": ref.Project.Slug, "incidente": id}}.By(authz.ActorOf(*u)))
	s.incidentClaimed(ctx, ref.Project, id)
	if r.PostFormValue("volver") == "incidente" {
		http.Redirect(w, r, incidentHref(ref, id), http.StatusSeeOther)
		return
	}
	http.Redirect(w, r, ref.Base()+"/verificacion", http.StatusSeeOther)
}

// releaseIncident suelta la toma: la propia o, quien gestiona el proyecto, la de otro.
func (s *Server) releaseIncident(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	p := ref.Project
	if u == nil || !s.authz.Can(ctx, actorOf(u), authz.ProjectLand, authz.ProjectRes(p)) {
		s.fail(w, r, http.StatusForbidden, "No puedes soltar este incidente", "Hace falta ser miembro del proyecto con permiso de escritura.")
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
		s.fail(w, r, http.StatusForbidden, "No puedes soltar este incidente", "Solo su dueño o quien gestiona el proyecto.")
		return
	}
	if err == nil {
		_, err = s.q.ReleaseIncidentClaim(ctx, store.ReleaseIncidentClaimParams{ProjectID: p.ID, IncidentID: id, UserID: o.UserID})
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos soltar el incidente", err.Error())
		return
	}
	s.audit.Log(ctx, audit.Event{OrgID: &p.OrgID, Action: "incident.release", ResourceKind: "incident", ResourceID: p.Slug + "/" + strconv.FormatInt(id, 10), IP: clientIP(r),
		Detail: map[string]any{"proyecto": p.Slug, "incidente": id, "de": o.Handle}}.By(authz.ActorOf(*u)))
	http.Redirect(w, r, incidentHref(ref, id), http.StatusSeeOther)
}
