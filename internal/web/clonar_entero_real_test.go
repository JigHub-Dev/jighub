package web_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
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
	"jighub/internal/jigdauth"
	"jighub/internal/jigdtest"
	"jighub/internal/politica"
	"jighub/internal/store"
	"jighub/internal/tokens"
	"jighub/internal/web"
)

// Un proyecto es público o privado entero: con «[net] public_reads_include_private», lo que copia y lee de uno público quien
// no tiene cuenta, o la tiene y no es miembro, es lo de un miembro, también las rutas que su jig.toml marca «[export]
// private», las de ahora y las de la historia. El Git no entra en la comparación: jig no lo saca con esas rutas en la
// historia, tampoco a un miembro («private_paths»). Pide JIGHUB_E2E_JIGD y JIGHUB_E2E_JIG de un jig que conozca el ajuste.
func TestRealClonarSinCuentaBajaTodo(t *testing.T) {
	motor, err := os.ReadFile(jigdtest.Binary(t))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(motor, []byte("public_reads_include_private")) {
		t.Skip("este jigd no conoce public_reads_include_private")
	}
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
	// «dpop = optional»: la CLI entra con un token de archivo. Lo de [net] es lo que escribe «lecturas aplicar».
	jd := jigdtest.Start(t, jigdtest.Delegates(), jigdtest.Config(fmt.Sprintf(`[net]
listen = %q
tls_cert = %q
tls_key = %q
public_url = %q
public_reads = true
public_reads_include_private = true

[auth]
approvers = "human"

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

	// La historia: una ruta reservada que cambia, otra que solo queda en la historia y un cambio que solo toca lo reservado.
	const p = "entero"
	jd.Create(p, map[string]string{"README.md": "# Entero\n", "jig.toml": "[export]\nprivate = [\"secreto/**\"]\n",
		"secreto/clave.txt": "VIEJA\n", "secreto/borrado.txt": "BORRADA\n"})
	jd.Land(p, "", "algo más", map[string]string{"docs/a.txt": "a\n", "secreto/clave.txt": "MEDIA\n"})
	jd.Land(p, "", "solo toca lo reservado", map[string]string{"secreto/clave.txt": "CENTINELA\n"})
	tip := jd.Delete(p, "fuera lo borrado", "secreto/borrado.txt")

	issuer := &jigdauth.Issuer{Iss: origin, Aud: public, Accounts: q, Authz: authz.New(q)}
	issuer.SetKeys(keys)
	nc, err := jigd.NewNet(jigd.NetConfig{URL: public, CAFile: cert, Auth: issuer})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Config{Mode: config.ModeSingle, BaseURL: origin, OrgSlug: "equipo", OrgName: "Equipo", OrgPublic: true, SyncAll: true,
		DataDir: t.TempDir(), JigdPublicURL: public}
	srv, err := web.New(ctx, cfg, pool, nc)
	if err != nil {
		t.Fatal(err)
	}
	srv.Bootstrap(ctx)
	for _, k := range []string{politica.SettingPublicReads, politica.SettingReadsApplied} {
		if err := q.SetInstanceSetting(ctx, store.SetInstanceSettingParams{Key: k, Value: "true"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(ctx, `UPDATE projects SET visibility = 'public'`); err != nil {
		t.Fatal(err)
	}
	srv.SyncVisibility(ctx)

	alta := func(handle string) store.User {
		u, err := q.CreateUser(ctx, store.CreateUserParams{Handle: handle, DisplayName: handle})
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	miembro, ajena := alta("miembro"), alta("ajena")
	if _, err := pool.Exec(ctx, `INSERT INTO project_roles (org_id, project_id, user_id, role, created_by)
		SELECT org_id, id, $1, 'contributor', $1 FROM projects WHERE slug = $2`, miembro.ID, p); err != nil {
		t.Fatal(err)
	}
	tk := tokens.New(pool, authz.New(q))
	ex := tokens.NewExchanger(tk, keys, authz.New(q), q, origin, []string{public})
	canje := func(u store.User) string {
		raw, _, err := tk.Create(ctx, accounts.Caller{Actor: authz.ActorOf(u), IP: "203.0.113.1"},
			tokens.CreateInput{Owner: u, Name: "lee", Permissions: []authz.Action{authz.ProjectRead, authz.UserRead}})
		if err != nil {
			t.Fatal(err)
		}
		res, refused := ex.Exchange(ctx, tokens.ExchangeRequest{GrantType: tokens.GrantTokenExchange, SubjectToken: raw, Audience: public, IP: "198.51.100.8"})
		if refused != nil {
			t.Fatal(refused)
		}
		t.Logf("alcances de %s: %q", u.Handle, res.Scope)
		return res.AccessToken
	}

	pem, err := os.ReadFile(cert)
	if err != nil {
		t.Fatal(err)
	}
	pool509 := x509.NewCertPool()
	pool509.AppendCertsFromPEM(pem)
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: pool509}}}
	pide := func(token, op string, args map[string]any) map[string]any {
		t.Helper()
		args["project"] = p
		b, _ := json.Marshal(map[string]any{"id": "1", "op": op, "args": args})
		r, err := http.NewRequest(http.MethodPost, public+"/v1/"+op, bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Content-Type", "application/json")
		if token != "" {
			r.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var out struct {
			OK     bool           `json:"ok"`
			Result map[string]any `json:"result"`
		}
		if err := json.Unmarshal(raw, &out); err != nil || !out.OK {
			t.Fatalf("%s: %d %.600s", op, resp.StatusCode, raw)
		}
		return out.Result
	}

	// jigDe es la máquina de alguien: su CLI con su jigd local, con su token o sin ninguno.
	jigDe := func(token string) (string, func(args ...string) string) {
		home, err := os.MkdirTemp("", "jhc")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(home) })
		env := []string{"HOME=" + home, "PATH=" + filepath.Dir(cli) + ":" + os.Getenv("PATH"),
			"JIG_CA_FILE=" + cert, "JIG_AGENT=prueba", "JIG_SEARCH=off", fmt.Sprintf("JIG_DIE_WITH_PID=%d", os.Getpid())}
		if token != "" {
			file := filepath.Join(home, "token")
			if err := os.WriteFile(file, []byte(token), 0o600); err != nil {
				t.Fatal(err)
			}
			env = append(env, "JIG_TOKEN_FILE="+file)
		}
		jigHome := home + "/j"
		return home, func(args ...string) string {
			t.Helper()
			c, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			cmd := exec.CommandContext(c, cli, args...)
			cmd.Dir, cmd.Env = home, append(env, "JIG_HOME="+jigHome)
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			if err := cmd.Run(); err != nil {
				t.Fatalf("jig %v: %v\n%s\n%s\n%s", args, err, stdout.String(), stderr.String(), jd.Log())
			}
			// Tras el clon, todo se le pide a la réplica que este dejó.
			if args[0] == "clone" {
				jigHome = home + "/j/remotes/" + addr
			}
			return stdout.String()
		}
	}

	// copia es todo lo que alguien se lleva y lee del proyecto: cada cosa con su nombre, para comparar una a una.
	copia := func(token string) map[string]string {
		t.Helper()
		got := map[string]string{}
		home, run := jigDe(token)
		run("clone", public+"/"+p)
		for tx := uint64(1); tx <= tip; tx++ {
			n := fmt.Sprintf("@%d", tx)
			got["tree "+n] = run("tree", "--project", p, n)
			tree := pide(token, "trunk_tree", map[string]any{"tx": tx})
			got["trunk_tree "+n] = fmt.Sprint(tree["manifest"], tree["data"])
		}
		for _, f := range []struct{ n, path string }{{"@1", "secreto/clave.txt"}, {"@1", "secreto/borrado.txt"}, {"@2", "secreto/clave.txt"}, {"@3", "secreto/clave.txt"}} {
			got["cat "+f.n+" "+f.path] = run("cat", "--project", p, f.n, f.path)
		}
		got["log"] = run("log", "--project", p)
		got["diff"] = run("diff", "--project", p, fmt.Sprintf("@1..@%d", tip), "--all")
		got["diff @3"] = run("diff", "--project", p, "@3", "--all")

		// Los registros que baja la copia, sin quién escribió cada cambio: a quien no es miembro jig le dice menos de eso.
		records := pide(token, "trunk_records", map[string]any{"from": 1})
		lines, err := base64.StdEncoding.DecodeString(fmt.Sprint(records["data"]))
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range bytes.Split(bytes.TrimSpace(lines), []byte("\n")) {
			var r struct{ Manifest, Changes, Motive any }
			if err := json.Unmarshal(line, &r); err != nil {
				t.Fatal(err)
			}
			b, _ := json.Marshal(r)
			got[fmt.Sprintf("registro %d", i+1)] = string(b)
		}

		// Los contenidos (blobs), tal como quedan en una carpeta de trabajo de la copia.
		work, _, _ := strings.Cut(run("start", "mirar", "--project", p), "\n")
		if !filepath.IsAbs(work) || !strings.HasPrefix(work, home) && !strings.Contains(work, filepath.Base(home)) {
			t.Fatalf("jig start no dio una carpeta de la prueba: %q", work)
		}
		var files []string
		err = filepath.WalkDir(work, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && d.Name() == ".jig" {
				return filepath.SkipDir
			}
			if d.Type().IsRegular() {
				b, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				rel, _ := filepath.Rel(work, path)
				files = append(files, fmt.Sprintf("%s %x", filepath.ToSlash(rel), sha256.Sum256(b)))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		got["carpeta"] = strings.Join(files, "\n")

		return got
	}

	// Sin jig, desde la web: el zip que baja un visitante lo arma jighub y también lleva lo reservado.
	for tx, want := range map[string]map[string]string{
		"@1":                    {"secreto/clave.txt": "VIEJA", "secreto/borrado.txt": "BORRADA"},
		fmt.Sprintf("@%d", tip): {"secreto/clave.txt": "CENTINELA"},
	} {
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, httptest.NewRequest(http.MethodGet, origin+"/equipo/"+p+"/descargar/"+tx+".zip", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("zip %s sin cuenta: %d %.600s", tx, w.Code, w.Body.String())
		}
		names, files := readZip(t, w.Body.Bytes())
		for path, text := range want {
			found := false
			for _, n := range names {
				if strings.HasSuffix(n, "/"+path) {
					found = strings.Contains(files[n].Content, text)
				}
			}
			if !found {
				t.Errorf("zip %s sin cuenta: falta %s con %q en %q", tx, path, text, names)
			}
		}
	}

	// La portada enseña la orden a un visitante. Con jigd en esta máquina no hay botón (JigdRemoteURL), así que se mira en
	// otra web que lo anuncia con un nombre público.
	named := cfg
	named.JigdPublicURL = "https://jigd.ejemplo.dev"
	shop, err := web.New(ctx, named, pool, nc)
	if err != nil {
		t.Fatal(err)
	}
	front := httptest.NewRecorder()
	shop.Handler().ServeHTTP(front, httptest.NewRequest(http.MethodGet, origin+"/equipo/"+p+"/", nil))
	if order := "jig clone https://jigd.ejemplo.dev/" + p; front.Code != http.StatusOK || !strings.Contains(front.Body.String(), order) {
		t.Errorf("la portada (%d) no enseña «%s» a un visitante", front.Code, order)
	}

	member := copia(canje(miembro))
	for key, want := range map[string]string{
		"cat @1 secreto/clave.txt": "VIEJA", "cat @1 secreto/borrado.txt": "BORRADA", "cat @3 secreto/clave.txt": "CENTINELA",
		"diff": "CENTINELA", "carpeta": "secreto/clave.txt", "tree @1": "secreto", "registro 3": "secreto/clave.txt",
	} {
		if !strings.Contains(member[key], want) {
			t.Fatalf("la copia del miembro no sirve de referencia: en %q falta %q:\n%s", key, want, member[key])
		}
	}
	for quien, token := range map[string]string{"sin cuenta": "", "cuenta no miembro": canje(ajena)} {
		got := copia(token)
		if len(got) != len(member) {
			t.Errorf("%s: %d cosas, el miembro %d", quien, len(got), len(member))
		}
		for key, want := range member {
			if got[key] != want {
				t.Errorf("%s no recibe lo de un miembro en %q:\n%s\n--- miembro ---\n%s", quien, key, got[key], want)
			}
		}
	}
}
