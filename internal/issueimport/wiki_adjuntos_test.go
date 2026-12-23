package issueimport

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Las rutas relativas de una wiki pasan a la dirección del origen, y ninguna forma de escribirlas lleva fuera de la wiki ni
// a otra máquina.
func TestWikiAssetsStayInTheOrigin(t *testing.T) {
	const hex = "0123456789abcdef0123456789abcdef"
	gl := &GitLab{project: GitLabProject{Server: "https://gitlab.ejemplo.test", Path: "grupo/app"}}
	src, absolute, ok := WikiAssets(gl)
	if !ok {
		t.Fatal("GitLab trae wiki")
	}
	const web = "https://gitlab.ejemplo.test/grupo/app"
	got := absolute("![a](uploads/" + hex + "/a.png) ![b](/uploads/" + hex + "/b.png) [c](otra-pagina) ![d](uploads/" + hex + "/..%2F..)")
	want := "![a](" + web + "/-/wikis/uploads/" + hex + "/a.png) ![b](" + web + "/uploads/" + hex + "/b.png) [c](otra-pagina) " +
		"![d](uploads/" + hex + "/..%2F..)"
	if got != want {
		t.Errorf("GitLab: %s", got)
	}
	for link, want := range map[string]bool{
		web + "/-/wikis/uploads/" + hex + "/a.png":                               true,
		web + "/uploads/" + hex + "/b.png":                                       true,
		web + "/-/wikis/uploads/" + hex + "/%2e%2e":                              false,
		web + "/-/wikis/../../otro":                                              false,
		"https://gitlab.fuera.test/grupo/app/-/wikis/uploads/" + hex + "/a.png":  false,
		"http://gitlab.ejemplo.test/grupo/app/-/wikis/uploads/" + hex + "/a.png": false,
		"https://gitlab.ejemplo.test/otro/app/-/wikis/uploads/" + hex + "/a.png": false,
		"http://169.254.169.254/latest/meta-data/":                               false,
	} {
		if _, ok := src.upload(link); ok != want {
			t.Errorf("GitLab %s: %v", link, ok)
		}
	}

	gt := &Gitea{project: GiteaProject{Server: "https://git.ejemplo.test/gitea", Path: "acme/app"}}
	src, absolute, _ = WikiAssets(gt)
	const raw = "https://git.ejemplo.test/gitea/acme/app/wiki/raw/"
	got = absolute("![a](img/mi%20foto.png) ![b](../../../etc/x.png) [p](Otra-Pagina) ![c](https://fuera.test/x.png)")
	want = "![a](" + raw + "img/mi%20foto.png) ![b](" + raw + "etc/x.png) [p](Otra-Pagina) ![c](https://fuera.test/x.png)"
	if got != want {
		t.Errorf("Gitea: %s", got)
	}
	for link, want := range map[string]bool{
		raw + "img/a.png":       true,
		raw + "%2e%2e/%2e%2e/x": false,
		raw + "a/../../../api":  false,
		"https://git.ejemplo.test/gitea/otro/app/wiki/raw/a.png": false,
		"https://git.ejemplo.test/admin":                         false,
	} {
		if _, ok := src.upload(link); ok != want {
			t.Errorf("Gitea %s: %v", link, ok)
		}
	}
}

// La web de GitLab no entiende el token de la API: no se le manda.
func TestGitLabWikiUploadGoesWithoutToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("PRIVATE-TOKEN") != "" || r.Header.Get("Authorization") != "" {
			t.Errorf("credencial en %s", r.URL.Path)
		}
		if !strings.HasPrefix(r.URL.Path, "/grupo/app/-/wikis/uploads/") {
			t.Errorf("ruta %s", r.URL.Path)
		}
		_, _ = io.WriteString(w, "datos")
	}))
	t.Cleanup(srv.Close)
	p, err := ParseGitLab(srv.URL, "grupo/app")
	if err != nil {
		t.Fatal(err)
	}
	g := NewGitLab("glpat-SECRETO", p)
	g.Hop = srv.Client().Transport
	src, _, _ := WikiAssets(g)
	id, ok := src.upload(srv.URL + "/grupo/app/-/wikis/uploads/0123456789abcdef0123456789abcdef/a.png")
	if !ok {
		t.Fatal("no la reconoce")
	}
	var got string
	err = src.picture(context.Background(), id, func(r io.Reader) error {
		b, err := io.ReadAll(r)
		got = string(b)
		return err
	})
	if err != nil || got != "datos" {
		t.Fatalf("descarga: %q %v", got, err)
	}
}
