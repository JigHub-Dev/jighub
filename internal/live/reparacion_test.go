package live_test

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/live"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// dobleAvisos es un jigd de juguete con una reversión y los avisos de reparación de P16 que se le pongan; con list nil es un jigd
// que todavía no conoce `notices`.
type dobleAvisos struct {
	aMano bool  // la reversión @4 la pidió alguien: no hay informe del verificador que la nombre
	held  []any // lo que el verificador sospecha y no revierte solo
	mu    sync.Mutex
	list  []map[string]any
}

func (d *dobleAvisos) set(list []map[string]any) { d.mu.Lock(); d.list = list; d.mu.Unlock() }

func (d *dobleAvisos) serve(t *testing.T) *jigd.Client {
	t.Helper()
	dir, _ := os.MkdirTemp("", "jh")
	t.Cleanup(func() { os.RemoveAll(dir) })
	ln, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	answer := func(op string) map[string]any {
		d.mu.Lock()
		defer d.mu.Unlock()
		var res any = map[string]any{}
		switch op {
		case "projects":
			res = map[string]any{"projects": []string{"jig"}}
		case "folders":
			res = map[string]any{"project": "jig", "tip": 4, "folders": []any{}, "trunk": map[string]any{"tip": 4, "green": 1}}
		case "verify_status":
			res = map[string]any{"enabled": true, "tip": 4, "incident": nil, "reverts": []any{
				map[string]any{"tx": 3, "revert_tx": 4, "agent": "robot", "motive": "rompe", "summary": "falló", "tests": []string{}, "time_ms": time.Now().UnixMilli()}}, "held": d.held}
		case "board":
			res = map[string]any{"approvals": map[string]any{"pending": 0}, "concerns": []any{}, "folders": []any{}}
		case "log":
			res = map[string]any{"project": "jig", "tip": 4, "records": []any{}}
		case "show":
			sh := map[string]any{"tx": 4, "time_unix_ms": 7, "agent": "jigd", "kind": map[string]any{"type": "revert", "of": 3}}
			if !d.aMano {
				sh["report"] = map[string]any{"revert": 4, "time_ms": 7}
			}
			res = sh
		case "diff": // lo que hizo la reversión @4: quitar un archivo
			res = map[string]any{"files": []any{map[string]any{"path": "nuevo.go", "op": "delete"}}}
		case "notices":
			if d.list == nil {
				return map[string]any{"ok": false, "error": map[string]any{"code": "InvalidArgument", "message": "operación desconocida: notices"}}
			}
			res = map[string]any{"project": "jig", "now_ms": time.Now().UnixMilli(), "notices": d.list, "next": nil}
		}
		return map[string]any{"ok": true, "result": res}
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				line, _ := bufio.NewReader(conn).ReadBytes('\n')
				var req struct{ ID, Op string }
				_ = json.Unmarshal(line, &req)
				resp := answer(req.Op)
				resp["id"] = req.ID
				b, _ := json.Marshal(resp)
				conn.Write(append(b, '\n'))
			}()
		}
	}()
	return jigd.New(filepath.Join(dir, "s"))
}

func aviso(state string, escalated bool) map[string]any {
	now := time.Now()
	n := map[string]any{"id": "R7", "kind": "broken", "tx": 3, "revert_tx": 4, "author": map[string]any{"agent": "robot"}, "tests": []string{"pkg::TestCobro"},
		"state": state, "created_ms": now.UnixMilli(), "author_until_ms": now.Add(30 * time.Minute).UnixMilli(), "expires_ms": now.Add(7 * 24 * time.Hour).UnixMilli(), "escalated": escalated}
	if state == "claimed" {
		n["claimed_by"], n["lease_until_ms"] = map[string]any{"agent": "bea"}, now.Add(15*time.Minute).UnixMilli()
	}
	return n
}

// Un aviso de reparación es un solo elemento de «Para mirar»: sustituye a la reversión, cambia de texto sin volver a avisar,
// vuelve a avisar al escalar y se cierra cuando jig deja de darlo por abierto.
func TestRepairNoticeIsOneInboxItem(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	owner, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: owner.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	d := &dobleAvisos{list: []map[string]any{aviso("pending", false)}}
	w := &live.Watcher{Q: q, JD: d.serve(t), Hub: notify.New(q, nil, nil), OrgSlug: "equipo"}
	step := func() (open []store.ListInboxRow) {
		t.Helper()
		if err := w.Step(ctx, p); err != nil {
			t.Fatal(err)
		}
		return countKind(t, q, owner, "reparacion")
	}
	got := step()
	if len(got) != 1 || !strings.Contains(got[0].Title, "@3 rompió el tronco de equipo/jig: falta repararlo") || !strings.Contains(got[0].Body, "Le toca a robot") ||
		!strings.Contains(got[0].Body, "caduca el ") || !strings.Contains(got[0].Body, "pkg::TestCobro") || got[0].Href != "/equipo/jig/cambio/4" ||
		!strings.Contains(got[0].Body, "La reversión quitó 1 archivo.") {
		t.Fatalf("al nacer: %+v", got)
	}
	if n := len(countKind(t, q, owner, "reversion")); n != 0 {
		t.Fatalf("la reversión con aviso de reparación no avisa aparte: %d", n)
	}
	first := got[0].ID

	// Cada paso completo vuelve a leer: un Watcher nuevo equivale a la siguiente lectura (o a reiniciar jighub).
	w = &live.Watcher{Q: q, JD: w.JD, Hub: w.Hub, OrgSlug: "equipo"}
	d.set([]map[string]any{aviso("claimed", false)})
	got = step()
	if len(got) != 1 || got[0].ID != first || !strings.Contains(got[0].Title, "lo repara bea") || !strings.Contains(got[0].Body, "Lo tiene bea hasta el ") {
		t.Fatalf("tomado: el mismo elemento reescrito: %+v", got)
	}

	w = &live.Watcher{Q: q, JD: w.JD, Hub: w.Hub, OrgSlug: "equipo"}
	d.set([]map[string]any{aviso("pending", true)})
	got = step()
	if len(got) != 1 || got[0].ID == first || !strings.Contains(got[0].Title, "sigue sin reparar") {
		t.Fatalf("escalado: vuelve a avisar y cierra el anterior: %+v", got)
	}

	w = &live.Watcher{Q: q, JD: w.JD, Hub: w.Hub, OrgSlug: "equipo"}
	d.set([]map[string]any{})
	if got = step(); len(got) != 0 {
		t.Fatalf("reparado: se cierra: %+v", got)
	}
}

// Un choque no tiene ningún @N (jig manda tx y revert_tx en null): el aviso nombra la aprobación y enlaza a ella, nunca a @0.
func TestConflictNoticeNamesTheApprovalNotATx(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	owner, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: owner.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	clash := func(id string) map[string]any {
		n := aviso("pending", false)
		n["id"], n["kind"], n["tx"], n["revert_tx"], n["tests"] = id, "conflict", nil, nil, []string{}
		return n
	}
	d := &dobleAvisos{list: []map[string]any{clash("C3"), clash("C2.entrega")}}
	w := &live.Watcher{Q: q, JD: d.serve(t), Hub: notify.New(q, nil, nil), OrgSlug: "equipo"}
	if err := w.Step(ctx, p); err != nil {
		t.Fatal(err)
	}
	got := countKind(t, q, owner, "reparacion")
	if len(got) != 2 {
		t.Fatalf("dos choques: %+v", got)
	}
	want := map[string][2]string{
		"C3":         {"El cambio aprobado A3 de robot ya no se une a equipo/jig: falta repararlo", "/equipo/jig/aprobaciones/historial#A3"},
		"C2.entrega": {"El cambio aprobado A2 de robot ya no se une al tronco entrega de equipo/jig: falta repararlo", "/equipo/jig"},
	}
	for _, n := range got {
		if x := want[n.Subject]; n.Title != x[0] || n.Href != x[1] || strings.Contains(n.Body, "@0") {
			t.Errorf("%s: %q %q %q", n.Subject, n.Title, n.Href, n.Body)
		}
	}
}

// Cada tronco numera sus @N: la rotura @3 de otro tronco no tapa ni cierra la reversión de @3 del principal, ni enlaza a su ficha.
func TestRepairNoticeOfAnotherTrunkLeavesTheMainRevertAlone(t *testing.T) {
	otro := aviso("pending", false)
	otro["id"] = "R4.propuesta/12"
	for name, first := range map[string][]map[string]any{
		"ya abierta al leer la reversión": {otro},
		"abierta después":                 {},
	} {
		t.Run(name, func(t *testing.T) {
			pool := dbtest.Pool(t)
			ctx := context.Background()
			q := store.New(pool)
			org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
			p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
			owner, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
			if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: owner.ID, Role: "owner"}); err != nil {
				t.Fatal(err)
			}
			d := &dobleAvisos{list: first}
			jd, hub := d.serve(t), notify.New(q, nil, nil)
			step := func() {
				t.Helper()
				if err := (&live.Watcher{Q: q, JD: jd, Hub: hub, OrgSlug: "equipo"}).Step(ctx, p); err != nil {
					t.Fatal(err)
				}
			}
			step()
			d.set([]map[string]any{otro})
			step()
			if n := len(countKind(t, q, owner, "reversion")); n != 1 {
				t.Fatalf("la reversión del principal sigue abierta: %d", n)
			}
			got := countKind(t, q, owner, "reparacion")
			if len(got) != 1 || got[0].Subject != "R4.propuesta/12" || got[0].Tx != nil ||
				got[0].Href != "/equipo/jig/comparar/propuesta~12@3..4" || !strings.Contains(got[0].Title, "@3 rompió el tronco propuesta/12 de equipo/jig") {
				t.Fatalf("aviso del otro tronco: %+v", got)
			}

			// La rotura del principal con esos mismos números es otro aviso, y esa sí sustituye a su reversión.
			main := aviso("pending", false)
			main["id"] = "R4"
			d.set([]map[string]any{otro, main})
			step()
			if n := len(countKind(t, q, owner, "reversion")); n != 0 {
				t.Fatalf("la rotura del principal sustituye a su reversión: %d", n)
			}
			if n := len(countKind(t, q, owner, "reparacion")); n != 2 {
				t.Fatalf("un aviso por tronco: %d", n)
			}
		})
	}
}

// Con un jigd sin `notices` nada cambia: la reversión avisa como siempre.
func TestWithoutRepairNoticesTheRevertStillNotifies(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	owner, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: owner.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	d := &dobleAvisos{}
	w := &live.Watcher{Q: q, JD: d.serve(t), Hub: notify.New(q, nil, nil), OrgSlug: "equipo"}
	if err := w.Step(ctx, p); err != nil {
		t.Fatal(err)
	}
	if n := len(countKind(t, q, owner, "reversion")); n != 1 {
		t.Fatalf("reversión: %d", n)
	}
	if n := len(countKind(t, q, owner, "reparacion")); n != 0 {
		t.Fatalf("sin avisos de reparación: %d", n)
	}
}

// «El servidor revirtió» solo sale de lo que hizo el verificador: una reversión pedida a mano, aunque la firme «jigd», no avisa.
func TestAManualRevertIsNotAnnouncedAsTheServers(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	owner, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: owner.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	d := &dobleAvisos{aMano: true}
	w := &live.Watcher{Q: q, JD: d.serve(t), Hub: notify.New(q, nil, nil), OrgSlug: "equipo"}
	if err := w.Step(ctx, p); err != nil {
		t.Fatal(err)
	}
	if n := len(countKind(t, q, owner, "reversion")); n != 0 {
		t.Fatalf("reversión a mano: %d avisos del servidor", n)
	}
}

// Lo revertido a mano tiene su aviso de reparación, pero no se le acusa de haber roto el tronco.
func TestRepairNoticeOfAManualRevertDoesNotBlame(t *testing.T) {
	pool := dbtest.Pool(t)
	ctx := context.Background()
	q := store.New(pool)
	org, _ := q.UpsertOrg(ctx, store.UpsertOrgParams{Slug: "equipo", Name: "Equipo"})
	p, _ := q.EnsureProject(ctx, store.EnsureProjectParams{OrgID: org.ID, Slug: "jig", Name: "jig", JigdProject: "jig", Visibility: "private"})
	owner, _ := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err := q.AddOrgMember(ctx, store.AddOrgMemberParams{OrgID: org.ID, UserID: owner.ID, Role: "owner"}); err != nil {
		t.Fatal(err)
	}
	d := &dobleAvisos{aMano: true, list: []map[string]any{aviso("pending", false)}}
	w := &live.Watcher{Q: q, JD: d.serve(t), Hub: notify.New(q, nil, nil), OrgSlug: "equipo"}
	if err := w.Step(ctx, p); err != nil {
		t.Fatal(err)
	}
	got := countKind(t, q, owner, "reparacion")
	if len(got) != 1 || !strings.Contains(got[0].Title, "@3 se revirtió en equipo/jig: falta repararlo") {
		t.Fatalf("aviso: %+v", got)
	}
}
