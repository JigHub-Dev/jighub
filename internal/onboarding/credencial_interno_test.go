package onboarding

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

// El ayudante contesta solo para el protocolo, la máquina y la ruta exactos del repositorio que se escribió. Se le pregunta con
// `git credential fill`, con los mismos argumentos y entorno que un clon.
func TestCredentialOnlyForTheExactRepository(t *testing.T) {
	const token = "secreto-de-prueba"
	u, err := url.Parse("https://git.ejemplo.test:8443/grupo/repo.git")
	if err != nil {
		t.Fatal(err)
	}
	tr, err := newTransport(u, token, nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.close()
	if strings.Contains(strings.Join(tr.args, " "), token) {
		t.Fatal("el token no va en la línea de comandos")
	}
	if !slices.Contains(tr.args, "http.followRedirects=false") || !slices.Contains(tr.args, "credential.useHttpPath=true") {
		t.Fatalf("faltan argumentos: %q", tr.args)
	}
	for _, c := range []struct {
		url  string
		want bool
	}{
		{"https://git.ejemplo.test:8443/grupo/repo.git", true},
		{"https://git.ejemplo.test:8443/grupo/repo.git/", true},
		{"https://git.ejemplo.test:8443/grupo/otro.git", false},
		{"https://git.ejemplo.test:8443/grupo/repo", false},
		{"https://git.ejemplo.test:8443/grupo/repo.git/mas", false},
		{"https://git.ejemplo.test/grupo/repo.git", false},
		{"https://otra.ejemplo.test:8443/grupo/repo.git", false},
		{"http://git.ejemplo.test:8443/grupo/repo.git", false},
	} {
		cmd := exec.Command("git", append(slices.Clone(tr.args), "credential", "fill")...)
		cmd.Dir, cmd.Env = t.TempDir(), tr.env
		cmd.Stdin = strings.NewReader("url=" + c.url + "\n\n")
		out, err := cmd.Output() // sin respuesta del ayudante, git pregunta a /usr/bin/true y no recibe nada
		if got := strings.Contains(string(out), "password="+token); got != c.want {
			t.Errorf("%s: entregó la credencial = %v, se esperaba %v (%v)", c.url, got, c.want, err)
		}
	}
}

func TestSinTokenNoCambiaLasRedirecciones(t *testing.T) {
	u, _ := url.Parse("https://git.ejemplo.test/grupo/repo.git")
	tr, err := newTransport(u, "", nil, false, false)
	if err != nil {
		t.Fatal(err)
	}
	defer tr.close()
	if slices.Contains(tr.args, "http.followRedirects=false") || strings.Contains(strings.Join(tr.env, " "), "GIT_JIGHUB_") {
		t.Fatalf("sin token no hay credencial que proteger: %q %q", tr.args, tr.env)
	}
}

func TestCleanAddress(t *testing.T) {
	const token = "secreto-de-prueba"
	for _, c := range []struct {
		to, want string
		repo     bool
	}{
		{"https://u:p@git.ejemplo.test/nuevo/repo.git/info/refs?service=git-upload-pack#x", "https://git.ejemplo.test/nuevo/repo.git", true},
		{"https://git.ejemplo.test/users/sign_in?volver=" + token, "https://git.ejemplo.test/users/sign_in", false},
		{"https://git.ejemplo.test/" + token + "/repo.git/info/refs", "https://git.ejemplo.test/%C2%ABtoken%C2%BB/repo.git", true},
		{"ftp://git.ejemplo.test/repo.git/info/refs", "", false},
		{"https://git.ejemplo.test/" + strings.Repeat("a", maxAddress) + "/info/refs", "", false},
	} {
		to, err := url.Parse(c.to)
		if err != nil {
			t.Fatal(err)
		}
		if got, repo := cleanAddress(to, token); got != c.want || repo != c.repo {
			t.Errorf("%s: %q %v, se esperaba %q %v", c.to, got, repo, c.want, c.repo)
		}
	}
}

// La dirección sin «.git» se completa solo si el origen redirige exactamente a ella, con o sin credencial para decirlo.
func TestWithGitSuffix(t *testing.T) {
	const token = "secreto-de-prueba"
	other := httptest.NewServer(http.NotFoundHandler())
	defer other.Close()
	var asked []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pass, withToken := r.BasicAuth()
		asked = append(asked, fmt.Sprintf("%s %v", r.URL.Path, withToken && pass == token))
		to := ""
		switch r.URL.Path {
		case "/g/p/info/refs":
			to = "/g/p.git/info/refs?" + r.URL.RawQuery
		case "/g/privado/info/refs":
			if !withToken {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			to = "/g/privado.git/info/refs"
		case "/g/movido/info/refs":
			to = "/nuevo/movido.git/info/refs"
		case "/g/fuera/info/refs":
			to = other.URL + "/g/fuera.git/info/refs"
		case "/g/cifrado/info/refs":
			to = "https://" + r.Host + "/g/cifrado.git/info/refs"
		case "/g/corto/info/refs":
			to = "/g/corto.git"
		}
		if to == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, to, http.StatusMovedPermanently)
	}))
	defer srv.Close()
	p := Policy{AllowHTTP: true, AllowPrivate: true}
	for _, c := range []struct{ path, token, want string }{
		{"/g/p", "", "/g/p.git"},
		{"/g/p", token, "/g/p.git"},
		{"/g/privado", token, "/g/privado.git"},
		{"/g/privado", "", "/g/privado"},
		{"/g/movido", token, "/g/movido"},
		{"/g/fuera", token, "/g/fuera"},
		{"/g/cifrado", token, "/g/cifrado"},
		{"/g/corto", token, "/g/corto"},
		{"/g/nada", token, "/g/nada"},
	} {
		u, _ := url.Parse(srv.URL + c.path)
		if got := p.withGitSuffix(context.Background(), u, c.token, "git-upload-pack").String(); got != srv.URL+c.want {
			t.Errorf("%s (token %v): %s", c.path, c.token != "", got)
		}
	}
	asked = nil
	u, _ := url.Parse(srv.URL + "/g/p")
	p.withGitSuffix(context.Background(), u, token, "git-upload-pack")
	if len(asked) != 1 || asked[0] != "/g/p/info/refs false" {
		t.Errorf("si redirige sin credencial, no se manda: %q", asked)
	}
	asked = nil
	u, _ = url.Parse(srv.URL + "/g/p.git")
	p.withGitSuffix(context.Background(), u, token, "git-upload-pack")
	if len(asked) != 0 {
		t.Errorf("con «.git» no hay nada que preguntar: %q", asked)
	}
}

func TestRedirectedSoloEnLasLineasDeGit(t *testing.T) {
	for out, want := range map[string]bool{
		"fatal: unable to access 'https://a/b.git/': The requested URL returned error: 301":     true,
		"error: RPC failed; HTTP 307 curl 22 The requested URL returned error: 307":             true,
		"remote: fatal: unable to access 'x': The requested URL returned error: 302":            false,
		"fatal: unable to access 'https://a/b.git/': The requested URL returned error: 404":     false,
		"Cloning into bare repository 'r'...\nfatal: unable to access 'x': returned error: 308": true,
	} {
		if got := redirected.MatchString(out); got != want {
			t.Errorf("%q: %v", out, got)
		}
	}
}
