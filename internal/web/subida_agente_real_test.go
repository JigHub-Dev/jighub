package web_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdtest"
	"jighub/internal/onboarding"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// Contra un jigd real y por la red: el token con el que un agente creó el proyecto, canjeado como lo canjea cualquiera, le sube su
// repositorio con la orden de Git exacta que trae la nota de la respuesta. jigd va con `dpop = "optional"` porque la prueba no firma con la llave que
// jig guarda en su carpeta; alcances y reclamaciones del token se miran igual.
func TestElAgenteSubeSuRepositorioAlProyectoQueCreo(t *testing.T) {
	cli := jigdtest.CLI(t)
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("sin git")
	}
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	az := authz.New(q)
	keys, err := tokens.NewKeyring(ctx, q, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	jwks := filepath.Join(dir, "jwks.json")
	jb, _ := json.Marshal(keys.JWKS(ctx))
	if err := os.WriteFile(jwks, jb, 0o644); err != nil {
		t.Fatal(err)
	}
	cert, key := redCert(t, dir)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	public := "https://" + addr
	jd := jigdtest.Start(t, jigdtest.Config(fmt.Sprintf(`[net]
listen = %q
tls_cert = %q
tls_key = %q
public_url = %q

[auth]
approvers = "human"

[auth.issuers.jighub]
iss = "http://localhost:8080"
audience = %q
jwks = %q
algs = ["Ed25519"]
dpop = "optional"
typ = ["at+jwt"]
max_lifetime_s = 300
require_client_id = true
`, addr, cert, key, public, public, "file://"+jwks)))

	cfg := config.Config{Mode: config.ModeSingle, BaseURL: "http://localhost:8080", OrgSlug: "equipo", OrgName: "Equipo", SyncAll: true, DataDir: t.TempDir()}
	client := jigd.New(jd.Socket)
	srv, err := web.New(ctx, cfg, pool, client)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	svc, err := onboarding.New(pool, client, az, make([]byte, 32), onboarding.Settings{WorkDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	srv.SetOnboarding(svc)
	svc.Remote = public

	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	org, err := q.GetOrgBySlug(ctx, "equipo")
	if err != nil {
		t.Fatal(err)
	}
	if err := q.UpsertOrgMember(ctx, store.UpsertOrgMemberParams{OrgID: org.ID, UserID: ana.ID, Role: "maintainer"}); err != nil {
		t.Fatal(err)
	}
	caller := accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"}
	bot, err := accounts.New(pool, az).CreateAgent(ctx, caller, accounts.AgentInput{Handle: "claude-ana"})
	if err != nil {
		t.Fatal(err)
	}
	tok := tokens.New(pool, az)
	raw, _, err := tok.Create(ctx, caller, tokens.CreateInput{Owner: bot, Name: "t", Permissions: []authz.Action{authz.ProjectCreate, authz.ProjectRead, authz.ProjectLand}})
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/orgs/equipo/projects/empty", strings.NewReader(`{"slug":"nuevo"}`))
	req.Header.Set("Authorization", "Bearer "+raw)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	var created struct {
		UploadCommand string `json:"upload_command"`
		UploadNote    string `json:"upload_note"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil || w.Code != 201 || created.UploadCommand == "" {
		t.Fatalf("crear: %d %s", w.Code, w.Body)
	}

	ex := tokens.NewExchanger(tok, keys, az, q, "http://localhost:8080", []string{public})
	res, refused := ex.Exchange(ctx, tokens.ExchangeRequest{GrantType: tokens.GrantTokenExchange, SubjectToken: raw, Audience: public, IP: "198.51.100.8"})
	if refused != nil {
		t.Fatal(refused)
	}
	t.Logf("alcances: %s", res.Scope)

	home, repo := t.TempDir(), t.TempDir()
	tokenFile := filepath.Join(home, "token")
	if err := os.WriteFile(tokenFile, []byte(res.AccessToken), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"HOME=" + home, "JIG_HOME=" + filepath.Join(home, ".jig"), "PATH=" + filepath.Dir(cli) + ":" + os.Getenv("PATH"),
		"JIG_TOKEN_FILE=" + tokenFile, "JIG_CA_FILE=" + cert, "GIT_CONFIG_NOSYSTEM=1", fmt.Sprintf("JIG_DIE_WITH_PID=%d", os.Getpid())}
	sh := func(line string) string {
		t.Helper()
		c, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		cmd := exec.CommandContext(c, "sh", "-c", line)
		cmd.Dir, cmd.Env = repo, env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s\n%s", line, err, out, jd.Log())
		}
		return string(out)
	}
	sh("git init -q -b main . && echo hola > leeme.txt && git add leeme.txt && git -c user.name=Ana -c user.email=ana@example.com commit -q -m uno")
	gitUpload := onboarding.UploadStep(public, "nuevo").Command
	if !strings.Contains(created.UploadNote, gitUpload) {
		t.Fatalf("la nota no trae la orden de Git: %s", created.UploadNote)
	}
	t.Log(sh(gitUpload))
	if got := string(jd.Call("log", map[string]any{"project": "nuevo"})); !strings.Contains(got, "uno") || !strings.Contains(got, "claude-ana") {
		t.Errorf("la historia no llegó firmada por el agente: %s", got)
	}
}
