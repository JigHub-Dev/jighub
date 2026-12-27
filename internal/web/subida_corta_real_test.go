package web_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"lukechampine.com/blake3"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/config"
	"jighub/internal/dbtest"
	"jighub/internal/jigd"
	"jighub/internal/jigdauth"
	"jighub/internal/jigdtest"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// Dos proyectos del mismo dueño: mientras uno sube mucho, a una subida corta del otro con `jig push` le sigue cabiendo lo suyo.
// Pide JIGHUB_E2E_JIGD y JIGHUB_E2E_JIG.
func TestRealSubidaCortaMientrasOtroProyectoSube(t *testing.T) {
	jigdtest.Binary(t)
	cli := os.Getenv("JIGHUB_E2E_JIG")
	if cli == "" {
		t.Skip("sin JIGHUB_E2E_JIG")
	}
	ctx := context.Background()
	pool := dbtest.Pool(t)
	q := store.New(pool)
	master := make([]byte, 32)
	_, _ = rand.Read(master)
	keys, err := tokens.NewKeyring(ctx, q, master)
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

[auth.issuers.jighub]
iss = %q
audience = %q
jwks = %q
algs = ["Ed25519"]
dpop = "optional"
typ = ["at+jwt"]
max_lifetime_s = 300
require_client_id = true
`, addr, cert, key, public, origin, public, "file://"+jwks)))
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

	const grande, chico = "grande", "chico"
	jd.Create(grande, map[string]string{"README.md": "# Grande\n"})
	jd.Create(chico, map[string]string{})

	issuer := &jigdauth.Issuer{Iss: origin, Aud: public, Accounts: q, Authz: authz.New(q)}
	issuer.SetKeys(keys)
	nc, err := jigd.NewNet(jigd.NetConfig{URL: public, CAFile: cert, Auth: issuer})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: origin, OrgSlug: "equipo", OrgName: "Equipo", SyncAll: true,
		DataDir: t.TempDir(), JigdPublicURL: public, StorageTotalMB: 512}
	srv, err := web.New(ctx, cfg, pool, nc)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)

	ana, err := q.CreateUser(ctx, store.CreateUserParams{Handle: "ana", DisplayName: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	tag, err := pool.Exec(ctx, `INSERT INTO project_roles (org_id, project_id, user_id, role, created_by)
		SELECT org_id, id, $1, 'contributor', $1 FROM projects WHERE slug IN ($2, $3)`, ana.ID, grande, chico)
	if err != nil || tag.RowsAffected() != 2 {
		t.Fatalf("papeles en los dos proyectos: %v %v", tag, err)
	}
	tk := tokens.New(pool, authz.New(q))
	ex := tokens.NewExchanger(tk, keys, authz.New(q), q, origin, []string{public})
	raw, _, err := tk.Create(ctx, accounts.Caller{Actor: authz.ActorOf(ana), IP: "203.0.113.1"},
		tokens.CreateInput{Owner: ana, Name: "sube", Permissions: []authz.Action{authz.ProjectRead, authz.UserRead, authz.ProjectLand}})
	if err != nil {
		t.Fatal(err)
	}

	// La máquina de ana: su CLI con su jigd local.
	home, err := os.MkdirTemp("", "jhc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	tokenFile := filepath.Join(home, "token")
	env := []string{"HOME=" + home, "JIG_HOME=" + home + "/j", "PATH=" + filepath.Dir(cli) + ":" + os.Getenv("PATH"),
		"JIG_CA_FILE=" + cert, "JIG_LANG=es", "JIG_AGENT=prueba", "JIG_SEARCH=off", "JIG_TOKEN_FILE=" + tokenFile,
		fmt.Sprintf("JIG_DIE_WITH_PID=%d", os.Getpid())}
	run := func(in string, args ...string) (string, error) {
		t.Helper()
		// El token de acceso dura poco: uno nuevo por orden.
		res, refused := ex.Exchange(ctx, tokens.ExchangeRequest{GrantType: tokens.GrantTokenExchange, SubjectToken: raw, Audience: public, IP: "198.51.100.8"})
		if refused != nil {
			t.Fatal(refused)
		}
		if err := os.WriteFile(tokenFile, []byte(res.AccessToken), 0o600); err != nil {
			t.Fatal(err)
		}
		c, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		cmd := exec.CommandContext(c, cli, args...)
		cmd.Dir, cmd.Env = in, env
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		return out.String(), err
	}
	ok := func(in string, args ...string) string {
		t.Helper()
		out, err := run(in, args...)
		if err != nil {
			t.Fatalf("jig %v: %v\n%s", args, err, out)
		}
		return out
	}

	src := filepath.Join(home, "chico")
	if err := os.MkdirAll(src, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "README.md"), []byte("# Chico\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ok(src, "init")
	dry := ok(src, "push", public, chico, "--dry-run")
	id := regexp.MustCompile(`Id del ensayo: ([0-9a-f]+)`).FindStringSubmatch(dry)
	if id == nil {
		t.Fatalf("sin id para confirmar:\n%s", dry)
	}
	ok(src, "push", public, chico, "--confirm", id[1])

	work := strings.TrimSpace(strings.SplitN(ok(src, "start", "datos"), "\n", 2)[0])
	data := make([]byte, 2<<20)
	_, _ = rand.Read(data)
	if err := os.WriteFile(filepath.Join(work, "datos.txt"), []byte(hex.EncodeToString(data)), 0o600); err != nil {
		t.Fatal(err)
	}
	ok(work, "land", "datos nuevos")

	// «grande» está subiendo: lo que espera en jig y aún no entró. jighub lo mira, como al avisarle jig de la subida.
	if err := srv.Space().CheckUploads(ctx); err != nil {
		t.Fatal(err)
	}
	blob := make([]byte, 1<<19)
	_, _ = rand.Read(blob)
	hash := blake3.Sum256(blob)
	err = jigd.New(jd.Socket).Call(ctx, "blob_put", map[string]any{"project": grande, "hash": hex.EncodeToString(hash[:]),
		"offset": 0, "data": blob, "last": true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Space().CheckUploads(ctx); err != nil {
		t.Fatal(err)
	}
	u, err := jigd.New(jd.Socket).Usage(ctx, chico)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("a «chico» le quedan %d KiB mientras «grande» sube", (u.Quota()-u.Billable())>>10)

	// La subida corta del otro, a la vez.
	if out, err := run(src, "push", public, chico); err != nil {
		t.Fatalf("la subida corta no entró: %v\n%s", err, out)
	}
}
