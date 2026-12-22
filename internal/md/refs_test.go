package md

import (
	"strings"
	"testing"
)

type fakeLinker struct{}

func (fakeLinker) Land(project string, tx uint64) (string, string, bool) {
	if tx > 100 {
		return "", "", false
	}
	p := project
	if p == "" {
		p = "jighub"
	}
	return "/e/" + p + "/cambio/" + itoa(tx), "cambio", true
}
func (fakeLinker) Item(project string, n uint64) (string, string, bool) {
	return "/e/jighub/issues/" + itoa(n), "", true
}
func (fakeLinker) Mention(name string) (string, bool) {
	if name == "ana" {
		return "/u/ana", true
	}
	return "", false
}

func TestTokens(t *testing.T) {
	src := "Arregla #12 y @13, ver acuario@7 y jig#3. Gracias @ana y @verde. `@14 #15` correo ana@correo.com [x @16](http://a) versión 1.2 @17."
	got := tokensOf([]byte(src))
	want := []string{"item::12", "land::13", "land:acuario:7", "item:jig:3", "mention:ana", "land::17"}
	if len(got) != len(want) {
		t.Fatalf("tokens = %+v", got)
	}
	for i, tk := range got {
		if tk.Key() != want[i] {
			t.Errorf("token %d = %s, quería %s", i, tk.Key(), want[i])
		}
	}
}

func TestRenderRich(t *testing.T) {
	out, err := RenderRich([]byte("Mira @13, #5, @ana, @nadie y @verde.\n\n<script>alert(1)</script>\n\n[x](javascript:alert(1)) `@13`"), fakeLinker{})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`<a class="ref ref-land" href="/e/jighub/cambio/13"`, `href="/e/jighub/issues/5"`, `href="/u/ana"`, `@nadie`, `ref-marcador`, `<code>@13</code>`} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en %s", want, out)
		}
	}
	for _, bad := range []string{"<script", "javascript:"} {
		if strings.Contains(out, bad) {
			t.Errorf("no debería contener %q: %s", bad, out)
		}
	}
	if strings.Contains(out, `href="/u/nadie"`) {
		t.Error("@nadie no debe enlazar")
	}
}

func TestExcerpt(t *testing.T) {
	if got := Excerpt("uno\n\ndos   tres", 20); got != "uno dos tres" {
		t.Fatal(got)
	}
	if got := Excerpt("abcdefghij", 5); got != "abcd…" {
		t.Fatal(got)
	}
}

func TestEscapedRefsAreText(t *testing.T) {
	if toks := tokensOf([]byte(`ver \#12 y \@ana`)); len(toks) != 0 {
		t.Fatalf("una referencia escapada no es referencia: %v", toks)
	}
	if toks := tokensOf([]byte(`barra doble \\#12`)); len(toks) != 1 {
		t.Fatalf("con la barra escapada la referencia sí cuenta: %v", toks)
	}
	html, _ := RenderRich([]byte(`ver \#12`), nil)
	if !strings.Contains(html, "ver #12") || strings.Contains(html, `\`) {
		t.Fatalf("la barra no debe pintarse: %s", html)
	}
}

func TestNeutralize(t *testing.T) {
	src := "Arregla #12 y @ana, mira `#13` y\n\n```\n#14 @bob\n```\n\n[#15](https://x.test) https://github.com/o/r/issues/12#issuecomment-5 ana@correo.com @7 \\#9"
	out := neutralized(src)
	if toks := tokensOf([]byte(out)); len(toks) != 0 {
		t.Fatalf("quedan referencias tras neutralizar: %v\n%s", toks, out)
	}
	for _, want := range []string{`\#12`, `\@ana`, `\@7`, "`#13`", "#14 @bob", "[#15]"} {
		if !strings.Contains(out, want) {
			t.Fatalf("falta %q en %q", want, out)
		}
	}
	if strings.Contains(out, `\\#9`) {
		t.Fatalf("no se debe duplicar la barra: %q", out)
	}
	if got := neutralized("sin nada"); got != "sin nada" {
		t.Fatal(got)
	}
	html, _ := RenderRich([]byte(out), fakeLinker{})
	if strings.Contains(html, "ref ref-") {
		t.Fatalf("se pintó una referencia: %s", html)
	}
}

func TestOrgQualifiedRefs(t *testing.T) {
	src := "Ver equipo/acuario#12 y equipo/acuario@3, también acuario#4, rutas/internas#7x, a/b/c#9 y `equipo/acuario#1`."
	got := tokensOf([]byte(src))
	want := []string{"item:equipo/acuario:12", "land:equipo/acuario:3", "item:acuario:4"}
	if len(got) != len(want) {
		t.Fatalf("tokens = %+v", got)
	}
	for i, tk := range got {
		if tk.Key() != want[i] {
			t.Errorf("token %d = %s, quería %s", i, tk.Key(), want[i])
		}
	}
	if got[0].Org != "equipo" || got[0].Project != "acuario" || got[0].Raw != "equipo/acuario#12" {
		t.Errorf("token org: %+v", got[0])
	}
}

type qualLinker struct{ fakeLinker }

func (qualLinker) Item(project string, n uint64) (string, string, bool) {
	return "/q/" + project + "/" + itoa(n), "", true
}

func TestOrgQualifiedRender(t *testing.T) {
	out, err := RenderRich([]byte("Mira equipo/acuario#12."), qualLinker{})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `href="/q/equipo/acuario/12"`) || !strings.Contains(out, ">equipo/acuario#12</a>") {
		t.Fatalf("no enlazó la forma con organización: %s", out)
	}
}

func TestQualify(t *testing.T) {
	src := "Ver #12, @7, acuario#3, equipo/acuario#4 y @ana; `#13`, \\#14 y [#15](https://x.test)."
	out := qualified(src, "jighub")
	for _, want := range []string{"jighub#12", "jighub@7", " acuario#3", "equipo/acuario#4", "@ana", "`#13`", `\#14`, "[#15]"} {
		if !strings.Contains(out, want) {
			t.Fatalf("falta %q en %q", want, out)
		}
	}
	if strings.Contains(out, "jighubacuario") || strings.Contains(out, "jighubequipo") || strings.Contains(out, "jighub@ana") {
		t.Fatalf("calificó de más: %q", out)
	}
	if got := qualified("sin nada", "jighub"); got != "sin nada" {
		t.Fatal(got)
	}
}
