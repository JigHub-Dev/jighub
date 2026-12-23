package md

import (
	"context"
	"strings"
	"testing"
)

// conReglas es un linker que no resuelve nada de jighub y trae las referencias automáticas de un proyecto.
type conReglas []Autolink

func (conReglas) Land(string, uint64) (string, string, bool) { return "", "", false }
func (conReglas) Item(string, uint64) (string, string, bool) { return "", "", false }
func (conReglas) Mention(string) (string, bool)              { return "", false }
func (r conReglas) Autolinks() []Autolink                    { return r }

var jira = conReglas{{Prefix: "JIRA-", URL: "https://ejemplo.atlassian.net/browse/JIRA-<num>"}}

func TestCheckAutolinkHostil(t *testing.T) {
	for _, u := range []string{
		"javascript:alert(<num>)", "JavaScript://x/<num>", "data:text/html,<num>", "vbscript:<num>", "file:///etc/<num>", "//ejemplo.com/<num>",
		"ejemplo.com/<num>", "/ruta/<num>", "HTTPS://ejemplo.com/<num>", "https://usuario:clave@ejemplo.com/<num>", "https://usuario@ejemplo.com/<num>",
		"https://<num>.ejemplo.com/", "https://ejemplo.com<num>/", "https:///<num>", "https://:443/<num>", "https://ejemplo.com/sin-numero",
		"https://ejemplo.com/\"<num>", "https://ejemplo.com/'<num>", "https://ejemplo.com/<script><num>", "https://ejemplo.com\\@malo.com/<num>",
		"https://ejemplo.com/ <num>", "https://ejemplo.com/\n<num>", "https://ejemplo.com/\t<num>", "https://еjemplo.com/<num>",
		"https://ejemplo.com%40malo.com/<num>", "https://ejemplo.com/<num>" + strings.Repeat("a", MaxAutolinkURL),
	} {
		if CheckAutolink("JIRA-", u) == nil {
			t.Errorf("se admitió la dirección %q", u)
		}
	}
	for _, u := range []string{
		"https://ejemplo.atlassian.net/browse/JIRA-<num>", "http://tickets.interno:8080/t?id=<num>&v=1", "https://ejemplo.com/#/t/<num>",
		"https://[2001:db8::1]/t/<num>", "https://ejemplo.com/a%20b/<num>",
	} {
		if err := CheckAutolink("JIRA-", u); err != nil {
			t.Errorf("no se admitió %q: %v", u, err)
		}
	}
	for _, p := range []string{"", "J", "1A-", "-A", "A1", "JI RA-", "JIRA<", "JIRA\"", "TÍQUET-", strings.Repeat("a", MaxAutolinkPrefix+1)} {
		if CheckAutolink(p, "https://ejemplo.com/<num>") == nil {
			t.Errorf("se admitió el prefijo %q", p)
		}
	}
}

func TestAutoenlaceEnUnComentario(t *testing.T) {
	const want = `<a rel="noopener noreferrer nofollow ugc" class="ref ref-externa" href="https://ejemplo.atlassian.net/browse/JIRA-123">JIRA-123</a>`
	for _, src := range []string{"Ver JIRA-123.", "«JIRA-123»", "¿JIRA-123?", "**JIRA-123**", "(JIRA-123)", "- [ ] JIRA-123", "> JIRA-123", "| a |\n|---|\n| JIRA-123 |"} {
		out, err := RenderRich([]byte(src), jira)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, want) || strings.Count(out, "rel=") != 1 {
			t.Errorf("%q: %s", src, out)
		}
	}
	for _, src := range []string{
		"`JIRA-1`", "```\nJIRA-1\n```", "    JIRA-1", "[JIRA-1](https://otro.example/)", "[ver JIRA-1](https://otro.example/)", "![JIRA-1](x.png)",
		"https://otro.example/JIRA-1", "<https://otro.example/?t=JIRA-1>", "XJIRA-1", "éJIRA-1", "JIRA-1a", "JIRA-1.2", "JIRA-", `JIRA\-1`,
		"a/JIRA-1", "a.JIRA-1", "JIRA-1234567890123456789",
	} {
		out, err := RenderRich([]byte(src), jira)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(out, "ref-externa") {
			t.Errorf("%q no debía enlazar: %s", src, out)
		}
	}
	// El prefijo no mira mayúsculas; el texto queda como se escribió.
	if out, err := RenderRich([]byte("jira-123"), jira); err != nil || !strings.Contains(out, `href="https://ejemplo.atlassian.net/browse/JIRA-123">jira-123</a>`) {
		t.Errorf("jira-123: %v %s", err, out)
	}
	// Un prefijo con guion bajo, que goldmark parte en trozos.
	out, err := RenderRich([]byte("Arregla BUG_12 ya"), conReglas{{Prefix: "BUG_", URL: "https://b.example/<num>"}})
	if err != nil || !strings.Contains(out, `href="https://b.example/12">BUG_12</a>`) {
		t.Errorf("BUG_12: %v %s", err, out)
	}
}

func TestAutoenlaceSinReglasNoCambiaNada(t *testing.T) {
	const src = "# Título\n\nVer JIRA-1, `JIRA-2` y [x](https://a.example).\n- [ ] JIRA-3 :tada:\n"
	plain, err := RenderRich([]byte(src), nil)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := RenderRich([]byte(src), conReglas{}); err != nil || out != plain {
		t.Errorf("sin reglas cambió: %v\n%s\n%s", err, out, plain)
	}
	before, err := Render(context.Background(), []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if out, err := RenderAutolinked(context.Background(), []byte(src), nil); err != nil || out != before {
		t.Errorf("las notas sin reglas cambiaron: %v\n%s", err, out)
	}
	if out, err := RenderAutolinked(context.Background(), []byte(src), jira); err != nil || strings.Count(out, "ref-externa") != 2 {
		t.Errorf("notas con reglas: %v %s", err, out)
	}
}

func TestAutoenlaceEscapaYTopa(t *testing.T) {
	rules := []Autolink{{Prefix: "T-", URL: "https://a.example/s?x=1&t=<num>&n=<num>"}}
	got := AutolinkText(`<b>"T-7"</b>`, rules)
	want := `&lt;b&gt;&#34;<a rel="noopener noreferrer nofollow ugc" class="ref ref-externa" href="https://a.example/s?x=1&amp;t=7&amp;n=7">T-7</a>&#34;&lt;/b&gt;`
	if got != want {
		t.Errorf("AutolinkText: %s", got)
	}
	// Una regla que no pasa la comprobación no se pinta aunque esté guardada.
	if out := AutolinkText("T-7", []Autolink{{Prefix: "T-", URL: "javascript:alert(<num>)"}}); out != "T-7" {
		t.Errorf("regla hostil: %s", out)
	}
	many := strings.Repeat("T-1 ", maxAutolinked+100)
	if n := strings.Count(AutolinkText(many, rules), "<a "); n != maxAutolinked {
		t.Errorf("título: %d enlaces", n)
	}
	out, err := RenderRich([]byte(strings.Repeat("T-1\n\n", maxAutolinked+100)), conReglas(rules))
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(out, "<a "); n != maxAutolinked {
		t.Errorf("comentario: %d enlaces", n)
	}
}

// Las notas de versión pintan con RenderReadme: enlazan las referencias del proyecto, y sin ellas salen como antes.
func TestReferenciasAutomaticasEnNotasDeVersion(t *testing.T) {
	src := []byte("Arregla JIRA-7, no `JIRA-8` ni [JIRA-9](https://otro.ejemplo/x).")
	out, err := RenderReadme(src, HTMLOptions{Autolinks: jira})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `href="https://ejemplo.atlassian.net/browse/JIRA-7">JIRA-7</a>`) ||
		strings.Contains(out, "browse/JIRA-8") || strings.Contains(out, "browse/JIRA-9") {
		t.Fatalf("enlaces: %s", out)
	}
	if out, err = RenderReadme(src, HTMLOptions{}); err != nil || strings.Contains(out, "browse/") {
		t.Fatalf("sin reglas no enlaza: %v %s", err, out)
	}
}

// «jira-7» enlaza como «JIRA-7», con el texto tal como se escribió; entre dos reglas que solo cambian en eso gana la igual.
func TestAutoenlaceSinMirarMayusculas(t *testing.T) {
	rules := []Autolink{{Prefix: "JIRA-", URL: "https://a.example/<num>"}, {Prefix: "jira-", URL: "https://b.example/<num>"}}
	if out := AutolinkText("Jira-7", rules[:1]); !strings.Contains(out, `href="https://a.example/7">Jira-7</a>`) {
		t.Errorf("sin mirar mayúsculas: %s", out)
	}
	if out := AutolinkText("jira-7", rules); !strings.Contains(out, "https://b.example/7") {
		t.Errorf("la escrita igual gana: %s", out)
	}
	if got := MergeAutolinks(rules[:1], rules[1:]); len(got) != 1 {
		t.Errorf("la del proyecto gana a la de la organización: %v", got)
	}
}
