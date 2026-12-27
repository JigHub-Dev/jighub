package jigd_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
)

// scopedAuth firma con el alcance que diga grant, sin mirar permisos: aquí lo que se prueba es qué acepta jigd.
type scopedAuth struct {
	keys  *tokens.Keyring
	aud   string
	ana   store.User
	grant func(asked string) string
}

func (a scopedAuth) Token(ctx context.Context, r jigd.TokenRequest) (string, time.Time, error) {
	c := tokens.Claims{Iss: "https://jighub.e2e.test", Aud: a.aud, ClientID: "prueba", Sub: a.ana.Handle, UID: a.ana.ID.String(), Kind: a.ana.Kind, Human: a.ana.Handle,
		Scope: a.grant(r.Scope), Cnf: &tokens.Cnf{JKT: r.JKT}}
	tok, c, err := a.keys.Mint(ctx, c, uuid.Nil, time.Now())
	if err != nil {
		return "", time.Time{}, err
	}
	return tok, time.Unix(c.Exp, 0), nil
}

// netJigd arranca un jigd de prueba que atiende por la red a los tokens firmados con keys; public es también su audiencia.
func netJigd(t *testing.T, keys *tokens.Keyring, opts ...jigdtest.Option) (jd *jigdtest.Server, public, cert string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	jwks := filepath.Join(dir, "jwks.json")
	jb, _ := json.Marshal(keys.JWKS(ctx))
	if err := os.WriteFile(jwks, jb, 0o644); err != nil {
		t.Fatal(err)
	}
	cert, key := selfSigned(t, dir)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	public = "https://" + addr
	// Un jigd anterior a `project_group` no arranca con `group_claim`: solo va si el binario lo conoce.
	group := ""
	if bin, err := os.ReadFile(jigdtest.Binary(t)); err == nil && bytes.Contains(bin, []byte("group_claim")) {
		group = "group_claim = \"group\"\n"
	}
	jd = jigdtest.Start(t, append(opts, jigdtest.Config(fmt.Sprintf(`[net]
listen = %q
tls_cert = %q
tls_key = %q
public_url = %q
public_reads = true

[auth.issuers.jighub]
iss = "https://jighub.e2e.test"
audience = %q
jwks = %q
algs = ["Ed25519"]
dpop = "required"
typ = ["at+jwt"]
max_lifetime_s = 300
require_client_id = true
%s`, addr, cert, key, public, public, "file://"+jwks, group)))...)
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true})
		if err == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("jigd no escucha por la red: %v\n%s", err, jd.Log())
		}
	}
	return jd, public, cert
}

// Contra un jigd real: para cada operación que jighub envía, lo que jigd pide al que no lo tiene es de la clase de la tabla, y con
// el alcance que jighub pide jigd no la rechaza por permisos.
func TestRealAlcances(t *testing.T) {
	jigdtest.Binary(t)
	ctx := context.Background()
	q := store.New(dbtest.Pool(t))
	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "ana"})
	if err != nil {
		t.Fatal(err)
	}
	keys, err := tokens.NewKeyring(ctx, q, func() []byte { b := make([]byte, 32); _, _ = rand.Read(b); return b }())
	if err != nil {
		t.Fatal(err)
	}
	jd, public, cert := netJigd(t, keys)
	jd.Create("e2e", map[string]string{"a.txt": "a\n"})

	client := func(grant func(string) string) *jigd.Client {
		c, err := jigd.NewNet(jigd.NetConfig{URL: public, CAFile: cert, Auth: scopedAuth{keys: keys, aud: public, ana: ana, grant: grant}})
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	without := client(func(string) string { return "project:otro:read" })
	with := client(func(asked string) string { return asked })

	// Lo que jighub envía y el jigd de scripts/jig/JIG_VERSION todavía no tiene: `project_group` llegó en jig @275; las tareas en runners (`task_list`, `job_*`) tampoco las trae; `code_search` y `tree_files` son de jighubd: con este jig quedan apagadas; `git_bundle` es posterior. Al subir la
	// versión se quita de aquí lo que ya traiga, para exigirlo.
	pending := []string{"project_group", "task_list", "job_submit", "job_status", "job_cancel", "git_bundle", "token_revoke", "freeze_set", "freeze_remove", "freezes", "push_unlink", "runner_revoked", "code_search", "tree_files"}
	needed := func(err error) string {
		var je *jigd.Error
		var d struct{ Needed string }
		if errors.As(err, &je) && je.Code == "Forbidden" && json.Unmarshal(je.Details, &d) == nil {
			return d.Needed
		}
		return ""
	}
	checked := 0
	for _, op := range jigd.Ops() {
		want, err := jigd.ScopeFor(op, "e2e")
		if err != nil {
			t.Logf("%s: no se envía por red (%v)", op, err)
			continue
		}
		args := map[string]any{"project": "e2e"}
		err = without.Call(ctx, op, args, nil)
		var je *jigd.Error
		switch {
		case err != nil && !errors.As(err, &je):
			t.Logf("%s: este paquete no la registra (%v)", op, err)
			continue
		case errors.As(err, &je) && je.Code == jigd.CodeOutdated:
			if !slices.Contains(pending, op) {
				t.Errorf("jig no conoce «%s»: %v", op, err)
			}
			continue
		}
		if n := needed(err); n != "" {
			class := n[strings.LastIndex(n, ":")+1:]
			if !slices.Contains(strings.Fields(want), n) && !slices.Contains(strings.Fields(want), "all:"+class) {
				t.Errorf("«%s»: jig pide %s y jighub pide %q", op, n, want)
			}
		}
		if n := needed(with.Call(ctx, op, args, nil)); n != "" {
			t.Errorf("«%s»: con %q jig todavía pide %s", op, want, n)
		}
		checked++
	}
	if checked < 30 {
		t.Errorf("solo se comprobaron %d operaciones", checked)
	}

	// El alcance con el que jighub cierra sin persona (cierre.go) le basta a jigd para `trunk_close` y para nada más.
	only := client(func(string) string { return "project:e2e:trunk_close" })
	for _, op := range []string{"trunk_close", "trunk_create", "graft", "mark_create", "mark_move", "mark_delete", "land"} {
		n := needed(only.Call(ctx, op, map[string]any{"project": "e2e"}, nil))
		if (n == "") != (op == "trunk_close") {
			t.Errorf("con solo trunk_close, «%s» pide %q", op, n)
		}
	}
	if n := needed(only.Call(ctx, "trunk_close", map[string]any{"project": "otro"}, nil)); n == "" {
		t.Error("el alcance de cierre de un proyecto valió en otro")
	}
}
