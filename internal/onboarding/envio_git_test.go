package onboarding

import (
	"context"
	"errors"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// gitIn corre git en dir con un autor fijo y sin la configuración de la máquina.
func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_AUTHOR_NAME=Ana", "GIT_AUTHOR_EMAIL=ana@example.com", "GIT_COMMITTER_NAME=Ana", "GIT_COMMITTER_EMAIL=ana@example.com"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// sendRepo deja un repositorio con una confirmación y devuelve su carpeta y su cabeza.
func sendRepo(t *testing.T) (dir, head string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("sin git")
	}
	dir = t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	gitIn(t, dir, "commit", "-q", "--allow-empty", "-m", "uno")
	return dir, gitIn(t, dir, "rev-parse", "HEAD")
}

func pushTransport(t *testing.T, raw, token string, allowPrivate bool) (*transport, *url.URL) {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	tr, err := newTransport(u, token, nil, true, allowPrivate)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(tr.close)
	return tr, u
}

// Un destino que se movió: con token no se sigue la redirección (el servidor nuevo no recibe nada) y se dice la dirección nueva,
// tanto si el viejo redirige a cualquiera como si solo a quien trae la credencial.
func TestEnvioConTokenNoSigueRedirecciones(t *testing.T) {
	const token = "secreto-de-prueba"
	repo, head := sendRepo(t)
	var hits atomic.Int64
	moved := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusNotFound)
	}))
	defer moved.Close()
	for name, private := range map[string]bool{"público": false, "privado": true} {
		old := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, _, ok := r.BasicAuth(); private && !ok {
				w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			http.Redirect(w, r, moved.URL+"/demo.git/info/refs?"+r.URL.RawQuery, http.StatusMovedPermanently)
		}))
		defer old.Close()
		tr, u := pushTransport(t, old.URL+"/viejo.git", token, true)
		s := &Service{}
		dir := filepath.Join(t.TempDir(), "r.git")
		if err := newPushRepo(context.Background(), dir); err != nil {
			t.Fatal(err)
		}
		_, fetch := s.destinationHead(context.Background(), dir, tr, u, token, "main", 1<<20, false)
		push := s.pushGit(context.Background(), tr, u, repo, token, head, "main")
		for what, err := range map[string]error{"mirar la rama": fetch, "enviar": push} {
			var f *Failure
			if !errors.As(err, &f) || f.Code != CodeMoved || !f.Permanent {
				t.Fatalf("%s, %s: %v", name, what, err)
			}
			if !strings.Contains(f.Msg, "«"+moved.URL+"/demo.git»") || strings.Contains(f.Msg, token) {
				t.Errorf("%s, %s: %q", name, what, f.Msg)
			}
		}
	}
	if got := hits.Load(); got != 0 {
		t.Errorf("el servidor nuevo recibió %d peticiones", got)
	}
}

// git no llega a la red interna aunque la dirección se haya dado por buena antes: conecta por el proxy de netguard, que mira la
// IP al conectar.
func TestEnvioNoLlegaALaRedInternaAlConectar(t *testing.T) {
	repo, head := sendRepo(t)
	for _, raw := range []string{"http://127.0.0.1:1/x.git", "https://localhost:1/x.git"} {
		tr, u := pushTransport(t, raw, "", false)
		err := (&Service{}).pushGit(context.Background(), tr, u, repo, "", head, "main")
		var f *Failure
		if !errors.As(err, &f) || !f.Permanent || !strings.Contains(f.Msg, "red interna") {
			t.Errorf("%s: %v", raw, err)
		}
	}
}

// Una rama del destino que pasa del tope no sirve, aunque se traiga antes de la primera medida del vigilante.
func TestRamaDelDestinoQuePasaDelTope(t *testing.T) {
	src, _ := sendRepo(t)
	root := t.TempDir()
	gitIn(t, root, "clone", "-q", "--bare", src, filepath.Join(root, "copia.git"))
	srv := httptest.NewServer(&cgi.Handler{Path: filepath.Join(gitIn(t, root, "--exec-path"), "git-http-backend"),
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}})
	defer srv.Close()
	tr, u := pushTransport(t, srv.URL+"/copia.git", "", true)
	dir := filepath.Join(t.TempDir(), "r.git")
	if err := newPushRepo(context.Background(), dir); err != nil {
		t.Fatal(err)
	}
	_, err := (&Service{}).destinationHead(context.Background(), dir, tr, u, "", "main", 1, false)
	var f *Failure
	if !errors.As(err, &f) || f.Code != CodeTooBig {
		t.Fatalf("quería «demasiado grande»: %v", err)
	}
}

// El vigilante corta una carpeta que no crece, una que crece a gotas y una que pasa del tope.
func TestVigiaDeGit(t *testing.T) {
	for name, c := range map[string]struct {
		max    int64
		idle   time.Duration
		every  int // bytes que se añaden cada 100 ms
		tooBig bool
	}{
		"mudo":    {idle: 2 * time.Second},
		"a gotas": {idle: 2 * time.Second, every: 1},
		"pasada":  {max: 1 << 10, every: 4 << 10, tooBig: true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			f, err := os.Create(filepath.Join(dir, "pack"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			done, stopped := make(chan struct{}), make(chan struct{})
			defer close(done)
			g := watch(dir, c.max, c.idle, done, func() { close(stopped) })
			limit := time.After(30 * time.Second)
			for {
				select {
				case <-stopped:
					if g.tooBig.Load() != c.tooBig || g.stalled.Load() == c.tooBig {
						t.Fatalf("pasó el tope %v, parada %v", g.tooBig.Load(), g.stalled.Load())
					}
					return
				case <-limit:
					t.Fatal("no se cortó")
				case <-time.After(100 * time.Millisecond):
					if _, err := f.Write(make([]byte, c.every)); err != nil {
						t.Fatal(err)
					}
				}
			}
		})
	}
}

// Mirar la rama del destino antes de enviar lo nuevo no baja sus archivos; con withFiles, que es lo que queda si después no los
// diera, se le mira con ellos.
func TestMirarElDestinoNoBajaSusArchivos(t *testing.T) {
	src, _ := sendRepo(t)
	if err := os.WriteFile(filepath.Join(src, "a.txt"), []byte("uno\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, src, "add", "a.txt")
	gitIn(t, src, "commit", "-q", "-m", "dos")
	head := gitIn(t, src, "rev-parse", "HEAD")
	root := t.TempDir()
	gitIn(t, root, "clone", "-q", "--bare", src, filepath.Join(root, "copia.git"))
	gitIn(t, filepath.Join(root, "copia.git"), "config", "uploadpack.allowFilter", "true")
	srv := httptest.NewServer(&cgi.Handler{Path: filepath.Join(gitIn(t, root, "--exec-path"), "git-http-backend"),
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}})
	defer srv.Close()
	tr, u := pushTransport(t, srv.URL+"/copia.git", "", true)
	for _, c := range []struct {
		withFiles bool
		missing   int
	}{{false, 1}, {true, 0}} {
		tr.withFiles = c.withFiles
		dir := filepath.Join(t.TempDir(), "r.git")
		if err := newPushRepo(context.Background(), dir); err != nil {
			t.Fatal(err)
		}
		has, err := (&Service{}).destinationHead(context.Background(), dir, tr, u, "", "main", 1<<20, false)
		if err != nil || has != head {
			t.Fatalf("con archivos %v: %q, %v", c.withFiles, has, err)
		}
		out := gitIn(t, dir, "rev-list", "--objects", "--missing=print", destRef)
		if got := strings.Count(out, "?"); got != c.missing {
			t.Errorf("con archivos %v: faltan %d objetos y se esperaban %d\n%s", c.withFiles, got, c.missing, out)
		}
	}
}
