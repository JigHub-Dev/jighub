package live_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/approvals"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
)

type fake struct {
	mu       sync.Mutex
	incident any
	approval string
	created  int64          // lo que `project_info` dice que se creó el proyecto (0: no lo dice)
	decided  map[string]any // una aprobación ya decidida, tal como la lista jig (state, decision, tx…)
	records  []any          // lo que contesta `log`, del más nuevo al más viejo
	gen      int            // sube con cada cambio: `folders` lo devuelve para que el Watcher vea que algo cambió y relea el tablero
}

// decide hace que `approvals` devuelva la aprobación id ya decidida y no pendiente.
func (f *fake) decide(id, state string, decision map[string]any, tx any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.approval = ""
	f.gen++
	f.decided = map[string]any{"id": id, "agent": "bea", "task": "tocar pagos", "state": state, "motive": "zona", "created_unix_ms": 5, "decision": decision, "tx": tx}
}

func (f *fake) set(incident any, approval string) {
	f.mu.Lock()
	f.incident, f.approval = incident, approval
	f.gen++
	f.mu.Unlock()
}

func serve(t *testing.T, f *fake) *jigd.Client {
	t.Helper()
	dir, _ := os.MkdirTemp("", "jh")
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	now := time.Now().UnixMilli()
	handler := func(op string) any {
		f.mu.Lock()
		defer f.mu.Unlock()
		switch op {
		case "project_info":
			return map[string]any{"project": "jig", "tip": 3, "created_unix_ms": f.created}
		case "folders":
			return map[string]any{"project": "jig", "tip": 3, "folders": []any{}, "trunk": map[string]any{"tip": 3, "green": 1, "incident": f.incident, "unverified": 2 + f.gen}}
		case "verify_status":
			return map[string]any{"enabled": true, "incident": f.incident, "tip": 3,
				"reverts":  []any{map[string]any{"tx": 2, "revert_tx": 3, "agent": "ana", "motive": "rompe", "summary": "x", "time_ms": now, "recover": "jig reapply @2"}},
				"last_run": map[string]any{"ok": false, "tip": 3, "scope": "full", "time_ms": now, "duration_ms": 10}}
		case "board":
			p := 0
			if f.approval != "" {
				p = 1
			}
			return map[string]any{"approvals": map[string]any{"pending": p}}
		case "concerns":
			return map[string]any{"concerns": []any{map[string]any{"id": "N1", "by": "bea", "text": "ojo", "tx": 2}}}
		case "approvals":
			if f.approval == "" && f.decided != nil {
				return map[string]any{"approvals": []any{f.decided}}
			}
			if f.approval == "" {
				return map[string]any{"approvals": []any{}}
			}
			return map[string]any{"approvals": []any{map[string]any{"id": f.approval, "agent": "bea", "state": "pending", "motive": "zona", "created_unix_ms": 5}}}
		case "log":
			return map[string]any{"project": "jig", "tip": 3, "records": append([]any{}, f.records...)}
		case "show": // la reversión @3, con el informe del verificador
			return map[string]any{"tx": 3, "time_unix_ms": now, "kind": map[string]any{"type": "revert", "of": 2}, "report": map[string]any{"revert": 3, "time_ms": now}}
		}
		return map[string]any{}
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				line, _ := bufio.NewReader(c).ReadBytes('\n')
				var req struct {
					ID string
					Op string
				}
				_ = json.Unmarshal(line, &req)
				b, _ := json.Marshal(map[string]any{"id": req.ID, "ok": true, "result": handler(req.Op)})
				c.Write(append(b, '\n'))
			}()
		}
	}()
	return jigd.New(sock)
}

func TestStepPublishesOnceAndResolvesWhenCleared(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	u, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	f := &fake{}
	f.set(map[string]any{"id": 2, "opened_ms": time.Now().UnixMilli(), "summary": "pánico", "suspects": []int{2}, "responsible": map[string]any{"agent": "ana", "tx": 2}}, "A3")
	bus := live.NewBus()
	hub := notify.New(q, nil, bus)
	w := &live.Watcher{Q: q, JD: serve(t, f), Hub: hub, Bus: bus, OrgSlug: "equipo"}
	ch, cancel := bus.Subscribe(p.ID)
	defer cancel()
	if err := w.Step(ctx, p); err != nil {
		t.Fatal(err)
	}
	if err := w.Step(ctx, p); err != nil { // repetir no duplica
		t.Fatal(err)
	}
	items, err := q.ListInbox(ctx, store.ListInboxParams{UserID: u.ID, MaxFilas: 50})
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, it := range items {
		kinds[it.Kind]++
	}
	for _, k := range []string{"incidente", "reversion", "reparo", "aprobacion"} {
		if kinds[k] != 1 {
			t.Errorf("%s: %d avisos, esperaba 1 (todos: %v)", k, kinds[k], kinds)
		}
	}
	select {
	case s := <-ch:
		if s.Project != p.ID {
			t.Fatal("señal de otro proyecto")
		}
	default:
		t.Error("el cambio de estado debe avisar al Bus")
	}
	if runs, _ := q.ListVerifyRuns(ctx, store.ListVerifyRunsParams{ProjectID: p.ID, Limit: 5}); len(runs) != 1 {
		t.Errorf("la corrida se guarda una vez: %d", len(runs))
	}
	// Se cierra el incidente y se decide la aprobación: sus avisos salen de la bandeja.
	f.set(nil, "")
	if err := w.Step(ctx, p); err != nil {
		t.Fatal(err)
	}
	open, _ := q.ListInbox(ctx, store.ListInboxParams{UserID: u.ID, MaxFilas: 50})
	for _, it := range open {
		if it.Kind == "incidente" || it.Kind == "aprobacion" {
			t.Errorf("%s debía cerrarse", it.Kind)
		}
	}
}

func countKind(t *testing.T, q store.Querier, u store.User, kind string) []store.ListInboxRow {
	t.Helper()
	rows, err := q.ListInbox(context.Background(), store.ListInboxParams{UserID: u.ID, MaxFilas: 50})
	if err != nil {
		t.Fatal(err)
	}
	var out []store.ListInboxRow
	for _, r := range rows {
		if r.Kind == kind {
			out = append(out, r)
		}
	}
	return out
}

func TestDecisionNotifiesWhoAnswersForTheAgentOnceAndClosesThePendingNotice(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "internal"})
	people := map[string]store.User{}
	for h, role := range map[string]string{"carmen": "owner", "ana": "contributor", "bea": "contributor"} {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
		if _, err := q.CreateNameLinks(ctx, store.CreateNameLinksParams{OrgID: org.ID, Names: []string{h}, UserID: u.ID, CreatedBy: u.ID}); err != nil {
			t.Fatal(err)
		}
		people[h] = u
	}
	carmen, ana, bea := people["carmen"], people["ana"], people["bea"]
	f := &fake{}
	bus := live.NewBus()
	w := &live.Watcher{Q: q, JD: serve(t, f), Hub: notify.New(q, nil, bus), Bus: bus, OrgSlug: "equipo"}
	step := func() {
		t.Helper()
		if err := w.Step(ctx, p); err != nil {
			t.Fatal(err)
		}
	}

	// A3 espera: aviso de pendiente a quien aprueba; todavía nada para quien responde por «bea».
	f.set(nil, "A3")
	step()
	if n := len(countKind(t, q, carmen, "aprobacion")); n != 1 {
		t.Fatalf("el aviso de pendiente llega al dueño: %d", n)
	}
	if n := len(countKind(t, q, bea, "decision")); n != 0 {
		t.Fatalf("antes de decidir no hay aviso de decisión: %d", n)
	}

	// ana la aprueba y entra como @41.
	f.decide("A3", "landed", map[string]any{"by": "ana", "human": "ana", "time": 6}, 41)
	step()
	step() // repetir la pasada no duplica
	got := countKind(t, q, bea, "decision")
	if len(got) != 1 || got[0].Title != "Cambio «tocar pagos» aprobado: ya entró como @41" || got[0].Href != "/equipo/jig/aprobaciones/historial" || got[0].Subject != "A3" {
		t.Fatalf("bea responde por el agente y recibe la decisión una vez: %+v", got)
	}
	if n := len(countKind(t, q, ana, "decision")); n != 0 {
		t.Fatalf("quien decidió no recibe su propio aviso: %d", n)
	}
	if n := len(countKind(t, q, carmen, "aprobacion")); n != 0 {
		t.Fatalf("la decisión cierra el aviso de pendiente: %d", n)
	}

	// A4, que retenía la unión de la propuesta #3, se rechaza con motivo.
	if _, err := pool.Exec(ctx, `INSERT INTO conv_events (project_id, subject_kind, subject_key, kind, actor_kind, actor_name, data)
		VALUES ($1, 'proposal', '3', 'proposal_merge_pending', 'user', 'bea', '{"approval":"A4"}')`, p.ID); err != nil {
		t.Fatal(err)
	}
	f.set(nil, "A4")
	step()
	f.decide("A4", "rejected", map[string]any{"by": "ana", "human": "ana", "reason": "toca pagos sin prueba", "time": 7}, nil)
	step()
	rejected := countKind(t, q, bea, "decision")
	if !slices.ContainsFunc(rejected, func(r store.ListInboxRow) bool {
		return r.Title == "Propuesta #3 rechazada" && r.Href == "/equipo/jig/propuestas/3"
	}) {
		t.Fatalf("el aviso dice el resultado y la propuesta, sin quién, número ni motivo, y lleva a ella: %+v", rejected)
	}

	// A5 se aprueba pero tarda en entrar: se avisa cuando entra, no antes.
	f.set(nil, "A5")
	step()
	f.decide("A5", "approved", map[string]any{"by": "ana", "human": "ana", "time": 8}, nil)
	step()
	before := len(countKind(t, q, bea, "decision"))
	if n := len(countKind(t, q, carmen, "aprobacion")); n != 0 {
		t.Fatalf("aprobada y entrando ya no está pendiente: %d", n)
	}
	f.decide("A5", "landed", map[string]any{"by": "ana", "human": "ana", "time": 8}, 50)
	step()
	if after := len(countKind(t, q, bea, "decision")); after != before+1 {
		t.Fatalf("la decisión se avisa al entrar: antes %d, después %d", before, after)
	}
}

// Una aprobación que se decidió mientras jighub estaba apagado: su aviso de pendiente se cierra al arrancar y no se avisa de una
// decisión de la que no se vio el antes (podría ser de hace semanas).
func TestRestartClosesPendingNoticeDecidedWhileDownWithoutAnnouncingIt(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	carmen, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "carmen", DisplayName: "carmen"})
	bea, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "bea", DisplayName: "bea"})
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: carmen.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: bea.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	hub := notify.New(q, nil, nil)
	if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindApproval, Actor: "bea", Subject: "A3", Title: "A3 espera aprobación en jig", Key: "aprobacion:viejo:A3:5"}); err != nil {
		t.Fatal(err)
	}
	if n := len(countKind(t, q, carmen, "aprobacion")); n != 1 {
		t.Fatalf("antes del reinicio el aviso está abierto: %d", n)
	}
	f := &fake{}
	f.decide("A3", "landed", map[string]any{"by": "ana", "human": "ana", "time": 6}, 41) // se decidió con jighub apagado
	w := &live.Watcher{Q: q, JD: serve(t, f), Hub: hub, OrgSlug: "equipo"}
	if err := w.Step(ctx, p); err != nil {
		t.Fatal(err)
	}
	if n := len(countKind(t, q, carmen, "aprobacion")); n != 0 {
		t.Fatalf("al arrancar se cierra el aviso de una aprobación que ya no espera: %d", n)
	}
	if n := len(countKind(t, q, bea, "decision")); n != 0 {
		t.Fatalf("no se avisa de una decisión vieja: %d", n)
	}
}

func TestDecisionTitleSaysWhatHappened(t *testing.T) {
	tx := uint64(41)
	by := &jigd.ApprovalDecision{By: "x", Human: "ana", Reason: "toca pagos"}
	cases := []struct {
		a        jigd.Approval
		proposal string
		want     string
	}{
		{jigd.Approval{ID: "A3", Task: "tocar\npagos", State: "landed", Tx: &tx, Decision: by}, "", "Cambio «tocar pagos» aprobado: ya entró como @41"},
		{jigd.Approval{ID: "A3", State: "landed", Decision: by}, "7", "Propuesta #7 aprobada: ya entró"},
		{jigd.Approval{ID: "A3", State: "rejected", Decision: by}, "7", "Propuesta #7 rechazada"},
		{jigd.Approval{ID: "A3", State: "rejected", Decision: &jigd.ApprovalDecision{By: "ana", Reason: approvals.WithdrawReason}}, "7", "Propuesta #7 retirada sin revisar"},
		{jigd.Approval{ID: "A3", State: "rejected", Decision: by}, "", "Cambio rechazado"},
		{jigd.Approval{ID: "A3", State: "blocked", Decision: by, Report: []byte(`{"message":"choca con @40"}`)}, "", "Cambio aprobado, pero no pudo entrar"},
	}
	for _, c := range cases {
		if got := live.DecisionTitle(context.Background(), c.a, c.proposal, ""); got != c.want {
			t.Errorf("%s: %q, esperaba %q", c.a.State, got, c.want)
		}
	}
}

func TestUnLandQueNoSePudoPublicarSeReintenta(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	broken := &sinEvento{Querier: q}
	hub := notify.New(broken, nil, nil)
	// @1 ya se había anunciado: el Watcher sigue desde ahí.
	if _, err := hub.Publish(ctx, notify.Event{Project: p, Kind: notify.KindLand, Tx: 1, Title: "@1", Key: "land:" + p.ID.String() + ":1"}); err != nil {
		t.Fatal(err)
	}
	for tx := int64(2); tx <= 3; tx++ {
		if err := q.UpsertTrunkRecord(ctx, store.UpsertTrunkRecordParams{ProjectID: p.ID, Tx: tx, Parent: tx - 1, Kind: "land", Agent: "bea", Motive: "m",
			LandedAt: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
			t.Fatal(err)
		}
	}
	broken.tipo, broken.fallos = string(notify.KindLand), 1
	w := &live.Watcher{Q: q, JD: serve(t, &fake{}), Hub: hub, OrgSlug: "equipo"}
	if err := w.Step(ctx, p); err == nil {
		t.Fatal("un land sin publicar debe salir como error del paso")
	}
	for range 2 {
		if err := w.Step(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM events WHERE project_id = $1 AND kind = 'land'`, p.ID).Scan(&n); err != nil || n != 3 {
		t.Fatalf("cada land se anuncia una vez: %d (%v)", n, err)
	}
}

func TestUnaDecisionQueNoSePudoAvisarSeReintenta(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "internal"})
	bea, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "bea", DisplayName: "bea"})
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: bea.ID, Role: "contributor"}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.CreateNameLinks(ctx, store.CreateNameLinksParams{OrgID: org.ID, Names: []string{"bea"}, UserID: bea.ID, CreatedBy: bea.ID}); err != nil {
		t.Fatal(err)
	}
	broken := &sinEvento{Querier: q}
	f := &fake{}
	w := &live.Watcher{Q: q, JD: serve(t, f), Hub: notify.New(broken, nil, nil), OrgSlug: "equipo"}
	step := func() {
		t.Helper()
		if err := w.Step(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	f.set(nil, "A3")
	step()
	broken.tipo, broken.fallos = string(notify.KindDecision), 1
	landed := func() { f.decide("A3", "landed", map[string]any{"by": "ana", "human": "ana", "time": 6}, 41) }
	landed()
	if err := w.Step(ctx, p); err == nil {
		t.Fatal("una decisión sin avisar debe salir como error del paso")
	}
	if n := len(countKind(t, q, bea, "decision")); n != 0 {
		t.Fatalf("con la base caída no hay aviso: %d", n)
	}
	for range 2 {
		step()
	}
	if n := len(countKind(t, q, bea, "decision")); n != 1 {
		t.Fatalf("la decisión se reintenta y llega una vez: %d", n)
	}
}
