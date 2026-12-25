package webhooks_test

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

func TestTrabajoNuevoEnLaColaSoloAQuienLoMarca(t *testing.T) {
	typ := webhooks.QueueAdded
	if !webhooks.KnownType(typ) || !webhooks.Explicit(typ) || webhooks.NeedsLand(typ) {
		t.Fatalf("%s: tipo conocido, que se marca y sin project.land", typ)
	}
	if webhooks.Matches([]string{webhooks.Wildcard}, typ) || webhooks.Matches(webhooks.ExceptionTypes(), typ) {
		t.Fatalf("%s llega sin marcarlo", typ)
	}
	e := setup(t)
	all, marked := newRecv(200), newRecv(200)
	defer all.srv.Close()
	defer marked.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "todo", URL: all.srv.URL, Events: []string{"*"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "cola", URL: marked.srv.URL, Events: []string{typ}}); err != nil {
		t.Fatal(err)
	}
	ana, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	webhooks.Bridge{S: e.s}.QueuedWork(e.ctx, conv.Project{ID: e.p.ID}, issues.QueuedWork{Number: 7, Priority: 1, By: ana.ID})
	if all.count() != 0 || marked.count() != 1 {
		t.Fatalf("entregas: %d al comodín y %d al que lo marcó", all.count(), marked.count())
	}
	got := compacto(marked.hits[0].body)
	for _, want := range []string{`"number":7`, `"priority":"alta"`, `"needs":[]`, `"actor":"ana"`} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %s: %s", want, got)
		}
	}
	for _, never := range []string{`"title"`, `"body"`} {
		if strings.Contains(got, never) {
			t.Errorf("lleva %s: %s", never, got)
		}
	}
}

func TestMovimientosDeLaColaSoloAQuienLosMarca(t *testing.T) {
	types := []string{webhooks.QueueTaken, webhooks.QueueReleased, webhooks.QueueRelayed, webhooks.QueueFailed, webhooks.QueueRemoved, webhooks.QueueUnmatched, webhooks.QueueCapped}
	for _, typ := range types {
		if !webhooks.KnownType(typ) || !webhooks.Explicit(typ) || webhooks.NeedsLand(typ) || webhooks.Matches([]string{webhooks.Wildcard}, typ) {
			t.Fatalf("%s: tipo conocido que solo llega marcándolo", typ)
		}
	}
	e := setup(t)
	all, marked := newRecv(200), newRecv(200)
	defer all.srv.Close()
	defer marked.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "todo", URL: all.srv.URL, Events: []string{"*"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "cola", URL: marked.srv.URL, Events: types}); err != nil {
		t.Fatal(err)
	}
	b := webhooks.Bridge{S: e.s}
	p := conv.Project{ID: e.p.ID}
	until := time.Date(2026, 12, 23, 4, 0, 0, 0, time.UTC)
	for _, m := range []issues.QueueMove{
		{Number: 1, Kind: issues.MoveTaken, Agent: "uno", Until: until},
		{Number: 1, Kind: issues.MoveReleased, Agent: "uno", Tries: 1, MaxTries: 3},
		{Number: 1, Kind: issues.MoveTakenBack, Agent: "dos", MaxTries: 3},
		{Number: 1, Kind: issues.MoveRelayed, Agent: "tres", MaxTries: 3},
		{Number: 1, Kind: issues.MoveExpired, Agent: "cuatro", Tries: 1, MaxTries: 3},
		{Number: 1, Kind: issues.MoveReverted, Agent: "cinco", Tries: 2, MaxTries: 3, Tx: 77},
		{Number: 1, Kind: issues.MoveRemoved},
		{Number: 1, Kind: issues.MoveUnmatched, Reason: issues.ReasonNoneCan},
		{Number: 1, Kind: issues.MoveCapped, Agent: "seis", Cap: &issues.QueueCap{MaxTokens: 100, Tokens: 120}, Released: true},
	} {
		b.QueueMoved(e.ctx, p, m)
	}
	want := [][]string{
		{`"type":"queue.taken"`, `"agent":"uno"`, `"until":"2026-12-23T04:00:00Z"`},
		{`"type":"queue.released"`, `"outcome":"released"`, `"tries":1`, `"max_tries":3`},
		{`"type":"queue.released"`, `"outcome":"taken_back"`},
		{`"type":"queue.relayed"`, `"agent":"tres"`},
		{`"type":"queue.failed"`, `"outcome":"expired"`},
		{`"type":"queue.failed"`, `"outcome":"reverted"`, `"tx":77`},
		{`"type":"queue.removed"`, `"number":1`},
		{`"type":"queue.unmatched"`, `"reason":"none_can"`},
		{`"type":"queue.capped"`, `"declared_tokens":120`, `"max_tokens":100`, `"released":true`},
	}
	if all.count() != 0 || marked.count() != len(want) {
		t.Fatalf("entregas: %d al comodín y %d al que los marcó", all.count(), marked.count())
	}
	for k, parts := range want {
		got := compacto(marked.hits[k].body)
		for _, w := range parts {
			if !strings.Contains(got, w) {
				t.Errorf("falta %s: %s", w, got)
			}
		}
		for _, never := range []string{`"title"`, `"body"`, `"why"`, `"tried"`} {
			if strings.Contains(got, never) {
				t.Errorf("lleva %s: %s", never, got)
			}
		}
	}
}

// Lo del enjambre se recoge con GET …/events solo siendo miembro.
func TestElEnjambreSeRecogeSoloSiendoMiembro(t *testing.T) {
	e := setup(t)
	ana, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "duena", DisplayName: "Dueña"})
	if err != nil {
		t.Fatal(err)
	}
	bot, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: "obrero", DisplayName: "Obrero", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	b := webhooks.Bridge{S: e.s}
	b.QueueMoved(e.ctx, conv.Project{ID: e.p.ID}, issues.QueueMove{Number: 4, Kind: issues.MoveTaken, Agent: "obrero", Until: time.Now()})
	b.AgentStopped(e.ctx, e.p.ID, webhooks.AgentStop{Agent: &bot.ID, Reason: webhooks.StopBudget})
	list := func(member bool) []store.Event {
		rows, err := e.q.ListFeedEvents(e.ctx, store.ListFeedEventsParams{ProjectID: e.p.ID, Kinds: webhooks.FeedKinds(member), MaxRows: 10})
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	if rows := list(false); len(rows) != 0 {
		t.Fatalf("un visitante recoge %d", len(rows))
	}
	rows := list(true)
	if len(rows) != 2 || rows[0].Kind != webhooks.QueueTaken || rows[1].Kind != webhooks.AgentStopped {
		t.Fatalf("un miembro recoge %+v", rows)
	}
	for _, r := range rows { // el agente va por su cuenta, que se resuelve al leer
		if got := string(r.Data); !strings.Contains(got, bot.ID.String()) || strings.Contains(got, `"obrero"`) {
			t.Errorf("datos: %s", got)
		}
	}
}

func TestParadaDeUnAgenteSaleDondeTrabaja(t *testing.T) {
	for _, typ := range []string{webhooks.AgentResumed, webhooks.AgentContained} {
		if !webhooks.KnownType(typ) || !webhooks.Explicit(typ) || webhooks.Matches([]string{webhooks.Wildcard}, typ) {
			t.Fatalf("%s: tipo conocido que solo llega marcándolo", typ)
		}
	}
	e := setup(t)
	marked := newRecv(200)
	defer marked.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "paradas", URL: marked.srv.URL,
		Events: []string{webhooks.AgentStopped, webhooks.AgentResumed, webhooks.AgentContained}}); err != nil {
		t.Fatal(err)
	}
	ana, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	bot, err := e.q.CreateAgent(e.ctx, store.CreateAgentParams{Handle: "obrero", DisplayName: "Obrero", ResponsibleUserID: &ana.ID})
	if err != nil {
		t.Fatal(err)
	}
	b := webhooks.Bridge{S: e.s}
	x := webhooks.AgentState{Agent: &bot.ID, Reason: webhooks.StopHalted, By: ana.ID}
	b.AgentStateChanged(e.ctx, x) // no trabaja en ningún sitio: no sale
	if marked.count() != 0 {
		t.Fatalf("sin trabajar aquí: %d", marked.count())
	}
	if err := e.q.QueueAskedPut(e.ctx, store.QueueAskedPutParams{ProjectID: e.p.ID, UserID: bot.ID, Agent: "obrero", AssigneeID: &bot.ID,
		Can: []string{}, Folders: []string{}, Now: pgtype.Timestamptz{Time: time.Now(), Valid: true}}); err != nil {
		t.Fatal(err)
	}
	b.AgentStateChanged(e.ctx, x)
	x.Resumed = true
	b.AgentStateChanged(e.ctx, x)
	b.AgentStateChanged(e.ctx, webhooks.AgentState{Project: &e.p.ID, Reason: webhooks.StopHalted, By: ana.ID})
	b.AgentContained(e.ctx, bot.ID, ana.ID, nil)
	want := []string{`"type":"agent.stopped"`, `"type":"agent.resumed"`, `"type":"agent.stopped"`, `"type":"agent.contained"`}
	if marked.count() != len(want) {
		t.Fatalf("entregas: %d", marked.count())
	}
	for k, w := range want {
		if got := compacto(marked.hits[k].body); !strings.Contains(got, w) || !strings.Contains(got, `"actor":"ana"`) {
			t.Errorf("falta %s: %s", w, got)
		}
	}
}

func TestParadasSinCifrasDelTope(t *testing.T) {
	for _, typ := range []string{webhooks.QueueExhausted, webhooks.AgentStopped} {
		if !webhooks.KnownType(typ) || !webhooks.Explicit(typ) || webhooks.NeedsLand(typ) || webhooks.Matches([]string{webhooks.Wildcard}, typ) {
			t.Fatalf("%s: tipo conocido que solo llega marcándolo", typ)
		}
	}
	e := setup(t)
	marked := newRecv(200)
	defer marked.srv.Close()
	sc := webhooks.Scope{OrgID: e.org.ID, ProjectID: &e.p.ID}
	if _, _, err := e.s.Create(e.ctx, sc, nil, webhooks.Input{Name: "paradas", URL: marked.srv.URL,
		Events: []string{webhooks.QueueExhausted, webhooks.AgentStopped}}); err != nil {
		t.Fatal(err)
	}
	bot, err := e.q.CreateUser(e.ctx, store.CreateUserParams{Handle: "bot-parado", DisplayName: "TEXTO-RESERVADO"})
	if err != nil {
		t.Fatal(err)
	}
	b := webhooks.Bridge{S: e.s}
	until := time.Date(2026, 12, 21, 22, 0, 0, 0, time.UTC)
	b.AgentOffHours(e.ctx, e.p.ID, bot.ID, until)
	b.AgentOffHours(e.ctx, e.p.ID, bot.ID, until) // la misma parada no sale dos veces
	b.AgentStopped(e.ctx, e.p.ID, webhooks.AgentStop{Reason: webhooks.StopBudget})
	b.AgentStopped(e.ctx, e.p.ID, webhooks.AgentStop{Agent: &bot.ID, Reason: webhooks.StopMaxFiles, Tx: 142})
	b.QueueExhausted(e.ctx, conv.Project{ID: e.p.ID}, 7, "bot-parado", 3, 3)
	if marked.count() != 4 {
		t.Fatalf("entregas: %d", marked.count())
	}
	for k, want := range [][]string{
		{`"agent":"bot-parado"`, `"reason":"outside_hours"`},
		{`"reason":"budget"`},
		{`"agent":"bot-parado"`, `"reason":"max_files"`, `"tx":142`},
		{`"number":7`, `"tries":3`, `"max_tries":3`, `"agent":"bot-parado"`},
	} {
		got := compacto(marked.hits[k].body)
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("falta %s: %s", w, got)
			}
		}
		// De una parada no salen las cifras del tope ni hasta cuándo.
		for _, never := range []string{`"used"`, `"limit"`, `"period"`, `"until"`, "2026-12-21T22", "RESERVADO"} {
			if strings.Contains(got, never) {
				t.Errorf("lleva %s: %s", never, got)
			}
		}
	}
}

func TestElFeedLlevaLasCifrasDelEnjambre(t *testing.T) {
	e := setup(t)
	b := webhooks.Bridge{S: e.s}
	p := conv.Project{ID: e.p.ID}
	b.QueueMoved(e.ctx, p, issues.QueueMove{Number: 1, Kind: issues.MoveCapped, Agent: "seis", Cap: &issues.QueueCap{MaxTokens: 100, Tokens: 120}, Released: true})
	if err := b.QueueDrained(e.ctx, p, issues.QueueDrain{Done: 4, Exhausted: 1, Since: time.Now()}); err != nil {
		t.Fatal(err)
	}
	rows, err := e.q.ListFeedEvents(e.ctx, store.ListFeedEventsParams{ProjectID: e.p.ID, Kinds: webhooks.FeedKinds(true), MaxRows: 10})
	if err != nil || len(rows) != 2 {
		t.Fatalf("anotados: %d %v", len(rows), err)
	}
	want := [][]string{
		{`"declared_tokens":120`, `"max_tokens":100`, `"released":true`},
		{`"done":4`, `"exhausted":1`},
	}
	for k, parts := range want {
		got := compacto(rows[k].Data)
		for _, w := range parts {
			if !strings.Contains(got, w) {
				t.Errorf("falta %s: %s", w, got)
			}
		}
	}
}
