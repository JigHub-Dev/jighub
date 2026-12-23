package onboarding

// Ataques con un origen o un repositorio hechos para colgar o agotar al servidor.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestProgresoConUnaLineaEnorme(t *testing.T) {
	var got []string
	parseProgress(strings.NewReader(strings.Repeat("a", 3<<20)+"\rfinal\n"), func(l string) { got = append(got, l) })
	if len(got) != 2 || len(got[0]) != maxLine || got[1] != "final" {
		t.Fatalf("se trunca y se sigue leyendo: %d líneas", len(got))
	}
}

// treeBomb es un repositorio de unos pocos KB cuyo árbol se expande a millón y medio de archivos, más de los que se admiten. No
// más: sin el tope de memoria de la unidad, `git log --raw` guarda en memoria el cambio entero.
// Con wrap, todo el árbol cuelga de una carpeta con ese nombre.
func treeBomb(t *testing.T, wrap string) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "bomba.git")
	git := func(stdin string, args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@b", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@b")
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(out))
	}
	if out, err := exec.Command("git", "init", "--bare", "-q", "-b", "main", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	sha, mode, kind := git("x\n", "hash-object", "-w", "--stdin"), "100644", "blob"
	for _, n := range []int{100, 100, 150} {
		var in strings.Builder
		for i := range n {
			fmt.Fprintf(&in, "%s %s %s\tn%03d\n", mode, kind, sha, i)
		}
		sha, mode, kind = git(in.String(), "mktree"), "040000", "tree"
	}
	if wrap != "" {
		sha = git(fmt.Sprintf("040000 tree %s\t%s\n", sha, wrap), "mktree")
	}
	git("", "update-ref", "refs/heads/main", git("", "commit-tree", sha, "-m", "bomba"))
	return repo
}

func TestBombaDeArboles(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// En «node_modules» las rutas no entran al manifiesto de jig, pero cuentan igual.
	for _, wrap := range []string{"", "node_modules"} {
		repo := treeBomb(t, wrap)
		for _, history := range []bool{false, true} {
			var f *Failure
			if _, err := Analyze(ctx, repo, "main", true, history); !errors.As(err, &f) || f.Code != CodeTooBig || !f.Permanent {
				t.Errorf("%q, historia %v: era un fallo por tamaño que no se reintenta: %v", wrap, history, err)
			}
		}
	}
}

// Un servidor mudo y uno a gotas se cortan por falta de datos, mucho antes del plazo total.
func TestServidorMudoYAGotas(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		drip := strings.HasPrefix(r.URL.Path, "/gotas")
		if drip { // como texto, git lo toma por un servidor sencillo y espera el archivo entero
			w.Header().Set("Content-Type", "text/plain")
		}
		for {
			select {
			case <-release:
				return
			case <-r.Context().Done():
				return
			case <-time.After(300 * time.Millisecond):
				if drip {
					_, _ = w.Write([]byte("0"))
					w.(http.Flusher).Flush()
				}
			}
		}
	}))
	defer srv.Close()
	defer close(release)
	for _, name := range []string{"mudo", "gotas"} {
		u, err := url.Parse(srv.URL + "/" + name + ".git")
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		err = Clone(context.Background(), CloneOpts{URL: u, Dir: filepath.Join(t.TempDir(), "repo.git"), AllowHTTP: true, AllowPrivate: true,
			Idle: 3 * time.Second, Timeout: time.Minute})
		var f *Failure
		if !errors.As(err, &f) || !strings.Contains(f.Msg, "dejó de mandar datos") {
			t.Errorf("%s: %v", name, err)
		}
		if d := time.Since(start); d > 30*time.Second {
			t.Errorf("%s: tardó %s en cortarse", name, d)
		}
	}
}

// Lo que mata el sistema se reintenta; lo que daría lo mismo otra vez, no. Ninguno borra el clon (CodeTooBig lo borraría).
func TestLimiteDelSistema(t *testing.T) {
	for out, permanent := range map[string]bool{
		"error: index-pack died of signal 9": false,
		"git log: signal: killed":            false,
		"fatal: git aislado: git se detuvo por pasar un límite del servidor (memoria, tamaño de archivo o tiempo)": false,
		"fatal: el proceso aislado de git se detuvo antes de terminar":                                             false,
		"fatal: fork: Cannot allocate memory":                                                                      false,
		"fatal: Out of memory, malloc failed":                                                                      true,
		"fatal: mmap failed: Cannot allocate memory":                                                               true,
		"error: index-pack died of signal 25":                                                                      true,
		"error: index-pack died of signal 11":                                                                      true,
		"fatal: fsck error in pack objects":                                                                        true,
	} {
		if f := limitFailure(out); f == nil || f.Permanent != permanent || f.Code != CodeGit {
			t.Errorf("%q: %+v", out, f)
		}
	}
	if f := limitFailure("fatal: unable to access: Could not resolve host"); f != nil {
		t.Errorf("un fallo de red sí se reintenta: %+v", f)
	}
}
