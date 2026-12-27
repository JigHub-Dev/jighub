package esperapormi

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/dbtest"
	"jighub/internal/issues"
	"jighub/internal/jigd"
	"jighub/internal/porrevisar"
	"jighub/internal/proposals"
	"jighub/internal/store"
	"jighub/internal/topesagente"
)

// countingJig es un jigd de mentira: en cada proyecto hay cinco cambios retenidos, uno que no se revierte solo y un incidente
// abierto. Cada llamada tarda lo que una de verdad por su socket, y se cuentan.
func countingJig(t *testing.T, calls *atomic.Int64) *jigd.Client {
	t.Helper()
	dir, err := os.MkdirTemp("", "esp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	now := time.Now().UnixMilli()
	answer := func(op string) any {
		switch op {
		case "ping":
			return map[string]any{"capabilities": []string{}}
		case "approvals":
			var list []map[string]any
			for i := 1; i <= 5; i++ {
				list = append(list, map[string]any{"id": fmt.Sprintf("A%d", i), "state": "pending", "agent": "otro-bot",
					"motive": "toca la zona", "created_unix_ms": now - int64(i)*3_600_000})
			}
			return map[string]any{"approvals": list}
		case "trunks":
			return map[string]any{"trunks": []map[string]any{{"name": "principal"}}}
		case "verify_status":
			return map[string]any{"held": []map[string]any{{"tx": 7, "agent": "otro-bot", "time_unix_ms": now - 7_200_000}},
				"incident": map[string]any{"id": 1, "reason": "red", "opened_ms": now - 7_200_000, "suspects": []uint64{9}}}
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
				line, err := bufio.NewReader(c).ReadBytes('\n')
				if err != nil {
					return
				}
				var req struct {
					ID string `json:"id"`
					Op string `json:"op"`
				}
				_ = json.Unmarshal(line, &req)
				calls.Add(1)
				time.Sleep(2 * time.Millisecond)
				b, _ := json.Marshal(map[string]any{"id": req.ID, "ok": true, "result": answer(req.Op)})
				_, _ = c.Write(append(b, '\n'))
			}()
		}
	}()
	return jigd.New(sock)
}

// seed deja en cada proyecto veinte cosas que esperan por me, de casi cada clase, más cinco aprobaciones y lo del verificador en
// los que avisaron.
const seed = `
WITH p AS (SELECT id, row_number() OVER (ORDER BY slug) AS k FROM projects),
q AS (
  INSERT INTO agent_questions (project_id, agent, asker, owner, question, blocked, created_at, expires_at)
  SELECT p.id, 'claude-' || n, $2, $1, '¿Cuál de las dos ' || n || '?', true, now() - (p.k * n) * interval '1 minute', now() + interval '1 day'
  FROM p, generate_series(1, 4) n),
pr AS (
  INSERT INTO proposals (project_id, number, title, base_tx, author_kind, author_id, author_name, org_id)
  SELECT p.id, n, 'Propuesta ' || n, 1, 'user', $2, 'otra', (SELECT org_id FROM projects WHERE id = p.id) FROM p, generate_series(1, 4) n
  RETURNING id, project_id, number),
rev AS (
  INSERT INTO proposal_revisions (proposal_id, rev, base_tx, by_name) SELECT id, 1, 1, 'otra' FROM pr),
rv AS (
  INSERT INTO review_requests (project_id, tx, requested_name, requested_kind, requested_user_id, requested_by_kind, requested_by_id, requested_by_name, created_at)
  SELECT p.id, n, 'yo', 'user', $1, 'user', $2, 'otra', now() - n * interval '1 hour' FROM p, generate_series(1, 2) n),
h AS (
  INSERT INTO held_contributions (project_id, author_id, kind, title, body)
  SELECT p.id, $2, 'issue', 'Primera ' || n, 'x' FROM p, generate_series(1, 2) n),
i AS (
  INSERT INTO issues (project_id, number, title, author_kind, author_id, author_name)
  SELECT p.id, n, 'Tarea ' || n, 'user', $2, 'otra' FROM p, generate_series(1, 6) n
  RETURNING id, project_id, number),
tries AS (
  INSERT INTO issue_queue (issue_id, project_id, tries, added_at)
  SELECT id, project_id, $3, now() - interval '3 days' FROM i WHERE number <= 3),
free AS (
  INSERT INTO issue_queue (issue_id, project_id, added_at) SELECT id, project_id, now() - interval '2 days' FROM i WHERE number IN (4, 5)),
env AS (
  INSERT INTO environments (project_id, name, needs_approval, authors_excluded) SELECT p.id, 'produccion', true, p.k % 2 = 0 FROM p RETURNING id, project_id),
dep AS (
  INSERT INTO deployments (project_id, environment_id, tx, state, requested_by, requested_by_id)
  SELECT env.project_id, env.id, n, 'pedido', 'otra', $2 FROM env, generate_series(1, 2) n),
tr AS (
  INSERT INTO trunk_index (project_id, tx, parent, kind, human, agent, motive, task, folder, files, has_notes, landed_at)
  SELECT p.id, n, n - 1, 'land', 'otra', 'bot-' || (n % 20), 'cambio ' || n, 'tarea ' || n, '', 1, false, now() - (2000 - n) * interval '1 minute'
  FROM p, generate_series(1, 2000) n),
tree AS (
  INSERT INTO issue_parents (child_id, parent_id, created_by)
  SELECT a.id, b.id, 'otra' FROM i a JOIN i b ON b.project_id = a.project_id AND b.number = 6 WHERE a.number = 1),
link AS (
  INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel) SELECT p.id, p.id, 1, 2, 'fixes' FROM p WHERE p.k % 2 = 1),
ev AS (
  INSERT INTO events (project_id, kind, title, dedupe_key)
  SELECT p.id, k.kind, 'x', k.kind || p.k FROM p, (VALUES ('aprobacion'), ('incidente')) k(kind) WHERE p.k <= 25)
INSERT INTO token_budgets (project_id, period, tokens, since, stopped_at, stopped_period, set_by)
SELECT p.id, 'day', 1000, now(), now() - interval '1 hour', 'day', $1 FROM p`

type world struct {
	svc     Service
	actor   authz.Actor
	visible []store.Project
	queries *dbtest.Consultas
	calls   *atomic.Int64
	pool    *pgxpool.Pool
}

func newWorld(t *testing.T, projects int) world {
	t.Helper()
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	user := func(h string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		must(err)
		return u
	}
	me, other := user("yo"), user("otra")
	var orgs []store.Organization
	for i := range 5 {
		o, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: fmt.Sprintf("org%d", i), Name: "Org"})
		must(err)
		must(q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: o.ID, UserID: me.ID, Role: "contributor"}))
		orgs = append(orgs, o)
	}
	var visible []store.Project
	for i := range projects {
		o := orgs[i%len(orgs)]
		slug := fmt.Sprintf("p%02d", i)
		p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: o.ID, Slug: slug, Name: slug, JigdProject: slug, Visibility: "private"})
		must(err)
		must(q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: o.ID, ProjectID: p.ID, UserID: &me.ID, Role: "maintainer"}))
		visible = append(visible, p)
	}
	_, err := pool.Exec(ctx, seed, me.ID, other.ID, 99)
	must(err)
	_, err = pool.Exec(ctx, "ANALYZE")
	must(err)

	counted, queries := dbtest.Contado(t, pool)
	cq := store.New(counted)
	calls := &atomic.Int64{}
	svc := Service{Service: porrevisar.Service{Q: cq, Authz: authz.New(cq), JD: countingJig(t, calls),
		Props:     proposals.New(counted, cq, nil, conv.New(counted, cq), nil),
		Limits:    &topesagente.Service{Q: cq},
		Community: community.New(counted, cq)}}
	return world{svc: svc, actor: authz.ActorOf(me), visible: visible, queries: queries, calls: calls, pool: pool}
}

// run pide una página nueve veces y dice cuántas consultas y llamadas a jig costó la última, y los tiempos ordenados.
func (w world) run(t *testing.T, req Request) (list List, queries []string, calls int64, times []time.Duration) {
	t.Helper()
	for range 9 {
		w.queries.Tomar("")
		w.calls.Store(0)
		start := time.Now()
		out, err := w.svc.Waiting(context.Background(), w.actor, w.visible, req)
		if err != nil {
			t.Fatal(err)
		}
		times = append(times, time.Since(start))
		list, queries, calls = out, w.queries.Tomar(""), w.calls.Load()
	}
	slices.Sort(times)
	return list, queries, calls, times
}

// Con 50 proyectos y más de mil cosas, la página sale con un número de consultas que no crece con ellas y a jig se le pregunta a
// un número acotado de proyectos. La medida queda en el registro.
func TestManyProjectsCostTheSame(t *testing.T) {
	w := newWorld(t, 50)
	list, queries, calls, times := w.run(t, Request{})

	byQuery := map[string]int{}
	for _, s := range queries {
		byQuery[s]++ // entera: las escritas a mano empiezan por un salto de línea y por su primera línea se sumaban entre sí
	}
	var names []string
	for n := range byQuery {
		names = append(names, n)
	}
	slices.SortFunc(names, func(a, b string) int { return byQuery[b] - byQuery[a] })
	for _, n := range names {
		t.Logf("%4d  %.90s", byQuery[n], strings.Join(strings.Fields(n), " "))
	}
	t.Logf("cosas: %d (paradas %d, en la página %d, detrás %d, proyectos sin mirar %d, truncada %v); consultas: %d; llamadas a jig: %d; la más rápida %v, mediana %v",
		list.Total, list.Stopped, len(list.Items), list.Left, list.Skipped, list.Truncated, len(queries), calls, times[0], times[len(times)/2])

	if list.Total < 1000 || len(list.Items) != PageSize || list.Left != list.Total-PageSize {
		t.Fatalf("no junta lo sembrado: %d en total, %d en la página, %d detrás (%v)", list.Total, len(list.Items), list.Left, list.Counts)
	}
	seen := map[string]bool{}
	for _, it := range list.Items {
		if seen[it.Ref] {
			t.Errorf("repetida: %s", it.Ref)
		}
		seen[it.Ref] = true
	}
	for name, n := range byQuery {
		if n >= 50 {
			t.Errorf("una consulta por proyecto o por fila: %d veces %.300s", n, strings.Join(strings.Fields(name), " "))
		}
	}
	if len(queries) > 250 {
		t.Errorf("demasiadas consultas: %d", len(queries))
	}
	// 20 proyectos como mucho por fuente de jig, unas pocas llamadas cada uno.
	if calls > 120 {
		t.Errorf("demasiadas llamadas a jig: %d", calls)
	}
	// El objetivo es 100 ms; el margen y mirar la más rápida son por las máquinas compartidas y cargadas.
	if times[0] > 500*time.Millisecond {
		t.Errorf("tarda %v", times[0])
	}

	// La página más larga con cambios @N: cada uno busca su pedido en el tronco (100.000 cambios en total).
	var from int
	for from = 0; ; from += MaxPageSize {
		page, err := w.svc.Waiting(context.Background(), w.actor, w.visible, Request{From: from, Limit: MaxPageSize})
		if err != nil {
			t.Fatal(err)
		}
		if slices.ContainsFunc(page.Items, func(it Thing) bool { return it.Kind == porrevisar.KindChange }) || page.Next == 0 {
			break
		}
	}
	list, queries, _, times = w.run(t, Request{From: from, Limit: MaxPageSize})
	issue, auto := 0, 0
	for _, it := range list.Items {
		switch {
		case it.Kind != porrevisar.KindChange:
		case it.Pedido == nil:
			t.Errorf("sin pedido: %s", it.Ref)
		case it.Pedido.Number == 6:
			issue++
		case it.Pedido.Change > 0:
			auto++
		}
	}
	t.Logf("página de %d desde %d con %d cambios de issue y %d automáticos: %d consultas; la más rápida %v, mediana %v", len(list.Items), from, issue, auto,
		len(queries), times[0], times[len(times)/2])
	if issue == 0 || auto == 0 {
		t.Errorf("faltan pedidos: %d de issue, %d automáticos", issue, auto)
	}
	if times[0] > time.Second {
		t.Errorf("la página con cambios tarda %v", times[0])
	}

	// Lo que cuesta solo saber el pedido de los cien cambios a la vez: las mismas cuatro consultas que para uno.
	readable := map[uuid.UUID]issues.Readable{}
	var about []issues.About
	for _, p := range w.visible {
		readable[p.ID] = issues.Readable{Project: conv.Project{ID: p.ID, OrgID: p.OrgID, Slug: p.Slug}}
		about = append(about, issues.About{Project: p.ID, Change: 1}, issues.About{Project: p.ID, Change: 2})
	}
	times = times[:0]
	for range 9 {
		w.queries.Tomar("")
		start := time.Now()
		found, err := issues.RequestsOf(context.Background(), w.svc.Q, readable, about)
		if err != nil {
			t.Fatal(err)
		}
		times = append(times, time.Since(start))
		queries = w.queries.Tomar("")
		if i := slices.Index(found, nil); i >= 0 {
			t.Fatalf("sin pedido: %+v", about[i])
		}
	}
	slices.Sort(times)
	t.Logf("pedido de %d cambios de %d proyectos (%d en el tronco): %d consultas; la más rápida %v, mediana %v", len(about), len(w.visible),
		2000*len(w.visible), len(queries), times[0], times[len(times)/2])
	if len(queries) > 4 {
		t.Errorf("consultas de más para el pedido: %d", len(queries))
	}
}
