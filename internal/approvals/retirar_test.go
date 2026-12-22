package approvals_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/store"
)

// jigUnaAprobacion es un jigd con una aprobación que, al aprobarse, queda «blocked»: el estado que jig sí deja rechazar después.
type jigUnaAprobacion struct {
	mu       sync.Mutex
	state    string
	decision map[string]any
	decided  []string
	fields   map[string]any // lo que la aprobación trae además (parte_test.go)
	// alDecidir corre al recibir `approve` o `reject`, antes de contestar.
	alDecidir func()
}

func (f *jigUnaAprobacion) handle(op string, args map[string]any) (any, bool) {
	if op == "approval" {
		f.mu.Lock()
		a := map[string]any{"id": "A1", "agent": "ana", "state": f.state, "decision": f.decision, "created_unix_ms": time.Now().UnixMilli()}
		maps.Copy(a, f.fields)
		f.mu.Unlock()
		time.Sleep(20 * time.Millisecond) // ensancha la ventana entre leer y decidir
		return a, true
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.alDecidir != nil && (op == "approve" || op == "reject") {
		f.alDecidir()
	}
	switch op {
	case "approve":
		if f.state == "rejected" {
			return nil, false
		}
		f.state, f.decision = "blocked", map[string]any{"by": args["by"]}
	case "reject":
		if f.state != "pending" && f.state != "blocked" {
			return nil, false
		}
		f.state, f.decision = "rejected", map[string]any{"by": args["by"], "reason": args["reason"]}
	default:
		return map[string]any{}, true
	}
	f.decided = append(f.decided, op)
	return map[string]any{"ok": true}, true
}

func (f *jigUnaAprobacion) client(t *testing.T) *jigd.Client {
	t.Helper()
	dir, err := os.MkdirTemp("", "jh")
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
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				line, err := bufio.NewReader(conn).ReadBytes('\n')
				if err != nil {
					return
				}
				var req struct {
					ID   string         `json:"id"`
					Op   string         `json:"op"`
					Args map[string]any `json:"args"`
				}
				_ = json.Unmarshal(line, &req)
				resp := map[string]any{"id": req.ID}
				if res, ok := f.handle(req.Op, req.Args); ok {
					resp["ok"], resp["result"] = true, res
				} else {
					resp["ok"], resp["error"] = false, map[string]any{"code": "Invalid", "message": "ya no se puede"}
				}
				b, _ := json.Marshal(resp)
				_, _ = conn.Write(append(b, '\n'))
			}()
		}
	}()
	return jigd.New(sock)
}

// Retirar y aprobar a la vez: queda una sola decisión, la primera, y quien llega tarde recibe ErrDecided.
func TestRetirarContraAprobarGanaElPrimero(t *testing.T) {
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app-carrera", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	user := func(h, role string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: h, DisplayName: h})
		if err != nil {
			t.Fatal(err)
		}
		if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &u.ID, Role: role}); err != nil {
			t.Fatal(err)
		}
		return u
	}
	ana, mara := user("ana", "contributor"), user("mara", "maintainer")
	for i := range 6 {
		fj := &jigUnaAprobacion{state: "pending"}
		svc := approvals.Service{Q: q, Authz: authz.New(q), JD: fj.client(t)}
		var wg sync.WaitGroup
		var approveErr, withdrawErr error
		approve := func() {
			defer wg.Done()
			_, approveErr = svc.Decide(ctx, authz.ActorOf(mara), p, "A1", true, "", "")
		}
		withdraw := func() {
			defer wg.Done()
			_, withdrawErr = svc.Withdraw(ctx, authz.ActorOf(ana), p, "A1", "")
		}
		first, second := approve, withdraw
		if i%2 == 1 {
			first, second = withdraw, approve
		}
		wg.Add(2)
		go first()
		go second()
		wg.Wait()
		switch {
		case approveErr == nil:
			if !errors.Is(withdrawErr, approvals.ErrDecided) || fj.state != "blocked" {
				t.Fatalf("ganó aprobar: retirar %v, estado %s", withdrawErr, fj.state)
			}
		case withdrawErr == nil:
			if !errors.Is(approveErr, approvals.ErrWithdrawn) || fj.state != "rejected" {
				t.Fatalf("ganó retirar: aprobar %v, estado %s", approveErr, fj.state)
			}
		default:
			t.Fatalf("alguien tenía que ganar: %v / %v", approveErr, withdrawErr)
		}
		if len(fj.decided) != 1 {
			t.Fatalf("una sola decisión en jig: %v", fj.decided)
		}
	}
}

// Ataque: quien aprueba o retira corta la petición con la decisión ya en jig, para que no conste en la auditoría de jighub.
func TestCortarAlDecidirNoBorraLaAuditoria(t *testing.T) {
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	org, err := q.CreateOrg(ctx, store.CreateOrgParams{Slug: "equipo", Name: "Equipo"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := q.CreateProject(ctx, store.CreateProjectParams{OrgID: org.ID, Slug: "app", Name: "app", JigdProject: "app-corte", Visibility: "public"})
	if err != nil {
		t.Fatal(err)
	}
	mara, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "mara", DisplayName: "mara"})
	if err != nil {
		t.Fatal(err)
	}
	if err := q.SetProjectUserRole(ctx, store.SetProjectUserRoleParams{OrgID: org.ID, ProjectID: p.ID, UserID: &mara.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	cortada, cortar := context.WithCancel(ctx)
	fj := &jigUnaAprobacion{state: "pending", alDecidir: cortar}
	svc := approvals.Service{Q: q, Authz: authz.New(q), JD: fj.client(t)}
	_, _ = svc.Decide(cortada, authz.ActorOf(mara), p, "A1", true, "", "")
	var n int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM audit_events WHERE action = 'approval.approve' AND actor_id = $1", mara.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("jig recibió %v y en la auditoría hay %d", fj.decided, n)
	}
}
