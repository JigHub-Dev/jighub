package onboarding

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	nfc = "\u00e9"
	nfd = "e\u0301"
)

// Los casos de bytes no válidos dan lo que da String::from_utf8_lossy, que es con lo que jig lee las rutas.
func TestNombreComoLoGuardaJig(t *testing.T) {
	for raw, want := range map[string]string{
		nfc:                    nfc,
		nfd:                    nfc,
		"\u212a":               "K",
		"a\xff\xfeb":           "a\ufffd\ufffdb",
		"a\xe2\x82b":           "a\ufffdb",
		"\xed\xa0\x80":         "\ufffd\ufffd\ufffd",
		"\xf0\x80\x80":         "\ufffd\ufffd\ufffd",
		"caf\xe9.txt":          "caf\ufffd.txt",
		"caf\xe8.txt":          "caf\ufffd.txt",
		"README":               "README",
		"Ang\u212bstro\u0308m": "Ang\u00c5str\u00f6m",
	} {
		if got := jigName([]byte(raw)); got != want {
			t.Errorf("%q: %q, se esperaba %q", raw, got, want)
		}
	}
}

// bareRepo arma confirmaciones con los nombres tal cual, sin pasar por el disco (el del Mac junta NFC y NFD).
type bareRepo struct {
	t    *testing.T
	dir  string
	head string
}

func newBareRepo(t *testing.T) *bareRepo {
	t.Helper()
	r := &bareRepo{t: t, dir: filepath.Join(t.TempDir(), "r.git")}
	if out, err := exec.Command("git", "init", "--bare", "-q", "-b", "main", r.dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	return r
}

func (r *bareRepo) git(stdin string, args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", r.dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=a", "GIT_AUTHOR_EMAIL=a@b", "GIT_COMMITTER_NAME=a", "GIT_COMMITTER_EMAIL=a@b")
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.Output()
	if err != nil {
		r.t.Fatalf("git %v: %v", args, err)
	}
	return strings.TrimSpace(string(out))
}

// commit confirma en main un árbol con esas rutas y devuelve su id.
func (r *bareRepo) commit(paths ...string) string {
	r.t.Helper()
	blob := r.git("x\n", "hash-object", "-w", "--stdin")
	var tree func(paths []string) string
	tree = func(paths []string) string {
		var in strings.Builder
		subs := map[string][]string{}
		for _, p := range paths {
			if dir, rest, nested := strings.Cut(p, "/"); nested {
				subs[dir] = append(subs[dir], rest)
			} else {
				fmt.Fprintf(&in, "100644 blob %s\t%s\x00", blob, p)
			}
		}
		for dir, rest := range subs {
			fmt.Fprintf(&in, "040000 tree %s\t%s\x00", tree(rest), dir)
		}
		return r.git(in.String(), "mktree", "-z")
	}
	args := []string{"commit-tree", tree(paths), "-m", "c"}
	if r.head != "" {
		args = append(args, "-p", r.head)
	}
	r.head = r.git("", args...)
	r.git("", "update-ref", "refs/heads/main", r.head)
	return r.head
}

func namesError(t *testing.T, dir, rev string, history bool) *Failure {
	t.Helper()
	_, err := Analyze(context.Background(), dir, rev, false, history)
	if err == nil {
		return nil
	}
	var f *Failure
	if !errors.As(err, &f) || f.Code != CodeNames || !f.Permanent {
		t.Fatalf("era un fallo de nombres que no se reintenta: %v", err)
	}
	return f
}

func TestNombresQueChocanEnLaPunta(t *testing.T) {
	both := []string{"«[U+00E9]»", "«e[U+0301]»"} // git las ordena por bytes: en el mensaje va primero la NFD
	for name, c := range map[string]struct {
		paths []string
		want  []string
	}{
		"dos archivos":         {[]string{nfc + ".txt", nfd + ".txt"}, []string{"carpeta raíz", "«[U+00E9].txt»", "«e[U+0301].txt»"}},
		"dos carpetas":         {[]string{nfc + "/a", nfd + "/b"}, both},
		"archivo y carpeta":    {[]string{nfc, nfd + "/b"}, both},
		"dentro de una":        {[]string{"docs/" + nfc, "docs/" + nfd}, []string{"«docs»", "«[U+00E9]»", "«e[U+0301]»"}},
		"bytes que no son utf": {[]string{"caf\xe8", "caf\xe9"}, []string{"caf[byte E8]", "caf[byte E9]"}},
		"ascii y su gemelo":    {[]string{"K", "\u212a"}, []string{"«K»", "[U+212A]"}},
	} {
		r := newBareRepo(t)
		r.commit(c.paths...)
		for _, history := range []bool{false, true} {
			f := namesError(t, r.dir, "main", history)
			if f == nil {
				t.Errorf("%s, historia %v: entró", name, history)
				continue
			}
			for _, w := range c.want {
				if !strings.Contains(f.Msg, w) {
					t.Errorf("%s: falta %q en %q", name, w, f.Msg)
				}
			}
		}
	}
}

// Un nombre en NFD solo, o el mismo en carpetas distintas, no choca con nada.
func TestNombresQueNoChocan(t *testing.T) {
	r := newBareRepo(t)
	r.commit(nfd+".txt", "a/"+nfc, "b/"+nfd, nfc+"x", "README", "readme.md")
	r.commit(nfc + ".txt") // de NFD a NFC entre una confirmación y otra es un cambio de nombre
	for _, history := range []bool{false, true} {
		if f := namesError(t, r.dir, "main", history); f != nil {
			t.Errorf("historia %v: %s", history, f.Msg)
		}
	}
}

func TestNombresQueChocanEnUnaConfirmacionAntigua(t *testing.T) {
	for name, paths := range map[string][]string{
		"en la raíz":        {nfc + ".txt", nfd + ".txt"},
		"en una subcarpeta": {"docs/" + nfc, "docs/" + nfd},
	} {
		r := newBareRepo(t)
		r.commit("limpio")
		bad := r.commit(paths...)
		r.commit(paths[0])
		tip := r.commit("limpio")
		if f := namesError(t, r.dir, "main", false); f != nil {
			t.Errorf("%s, sin historia la punta está limpia: %s", name, f.Msg)
		}
		f := namesError(t, r.dir, "main", true)
		if f == nil || !strings.Contains(f.Msg, "desde la confirmación "+bad[:12]) || !strings.Contains(f.Msg, "e[U+0301]") {
			t.Errorf("%s: %+v (se esperaba la confirmación %s)", name, f, bad[:12])
		}
		// El espejo mide «desde..hasta»: solo lo nuevo.
		if f := namesError(t, r.dir, bad+".."+tip, true); f != nil {
			t.Errorf("%s: la confirmación mala queda fuera del tramo: %s", name, f.Msg)
		}
	}
}

// Una rama fusionada no entra como @N propio: lo que jig escribe es la historia de primer padre.
func TestNombresEnUnaRamaFusionada(t *testing.T) {
	r := newBareRepo(t)
	base := r.commit("limpio")
	side := r.commit(nfc, nfd)
	r.head = base
	tree := r.git("", "rev-parse", base+"^{tree}")
	r.git("", "update-ref", "refs/heads/main", r.git("", "commit-tree", tree, "-p", base, "-p", side, "-m", "fusión"))
	if f := namesError(t, r.dir, "main", true); f != nil {
		t.Errorf("jig no trae el árbol de la rama fusionada: %s", f.Msg)
	}
}
