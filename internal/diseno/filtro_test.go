package diseno

import (
	"slices"
	"strings"
	"testing"
)

// El marco es la barrera, pero esto tampoco deja pasar nada que ejecute, navegue solo o cargue otro documento.
func TestFiltro(t *testing.T) {
	src := `<script>a()</script><iframe src="https://o.example"></iframe><form action="https://o.example"><input name="x"></form>
<meta http-equiv="refresh" content="0;url=https://o.example"><base href="https://o.example/"><link rel="stylesheet" href="https://o.example/a.css">
<object data="https://o.example"></object><embed src="https://o.example"><svg onload="a()"></svg><style>@import "https://o.example";</style>
<video src="https://o.example/v.mp4"></video><p onclick="a()"><a href="javascript:a()">x</a> <a href="data:text/html,x">y</a></p>`
	page, err := clean([]byte(src), "p{}</style><script>a()</script>", Rules{Host: "jighub.dev"})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"<script", "<iframe", "<form", "<input", "<meta", "<base", "<link", "<object", "<embed", "<svg",
		"<style", "<video", "onclick", "onload", "javascript:", "data:", "o.example"} {
		if strings.Contains(strings.ToLower(page.Body), bad) {
			t.Errorf("quedó %q en %s", bad, page.Body)
		}
	}
	if strings.Contains(page.CSS, "</") {
		t.Errorf("el CSS puede cerrar su <style>: %s", page.CSS)
	}
}

// Las imágenes del README de jighub pasan a pedirse por las rutas del marco, y sus enlaces por las mismas reglas.
func TestRelink(t *testing.T) {
	got := Relink(`<img src="/img?u=a&amp;f=b"><img src="/ana/perfil/crudo/@3/a.png"><img src="/otro/p/crudo/@1/a.png"><a href="/ana/perfil/crudo/@3/a.svg">s</a>`,
		Rules{Host: "jighub.dev"}, [2]string{"/img?", "/u/ana/diseno-web?"}, [2]string{"/ana/perfil/crudo/", "/u/ana/diseno-readme/"})
	for _, want := range []string{`src="/u/ana/diseno-web?u=a&amp;f=b"`, `src="/u/ana/diseno-readme/@3/a.png"`, `src="/otro/p/crudo/@1/a.png"`, "<a>s</a>"} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %s en %s", want, got)
		}
	}
}

// La página de una organización admite sus bloques y no los de un perfil, y al revés.
func TestBloquesDeOrganizacion(t *testing.T) {
	src := "<jh-miembros></jh-miembros><jh-calendario></jh-calendario>"
	org, err := clean([]byte(src), "", Rules{Host: "jighub.dev", Blocks: OrgBlocks})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(org.Blocks, []string{"miembros"}) {
		t.Errorf("organización: %v", org.Blocks)
	}
	person, err := clean([]byte(src), "", Rules{Host: "jighub.dev"})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(person.Blocks, []string{"calendario"}) {
		t.Errorf("perfil: %v", person.Blocks)
	}
}
