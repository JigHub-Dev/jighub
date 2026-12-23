package symbols

import (
	"context"
	"strings"
	"testing"
)

// Las claves de estas pruebas se arman a trozos para que no sean claves en el propio repositorio.
var (
	pemLine  = "MIIEowIBAAKCAQEAu1SU1LfVLPHCozMxH2Mo4lgO"
	pemTail  = "kYq7Rz2mWc9Tp4Xv6Nb8Hd3Fs5Gj1Lq0Ae2Ui"
	pemBegin = "-----BEGIN RSA PRIVATE " + "KEY-----"
	pemEnd   = "-----END RSA PRIVATE " + "KEY-----"
	ghToken  = "gh" + "p_" + strings.Repeat("Ab3dE7hJ9k", 4)[:36]
)

// Leer una función tapa lo mismo que se tapa en un archivo entero, sin mover las líneas ni cortar las definiciones largas.
func TestSourcesMasking(t *testing.T) {
	long := "\tx := 1 // relleno de una función larga, para pasar de cuatro mil bytes\n"
	many := strings.Repeat("\t_ = \"AKIA"+"Q7R2M9T4W6Y8Z3B5\"\n", 10001)
	for _, c := range []struct {
		name, src string
		has       []string
		lacks     []string
		lines     bool // el texto tiene tantas líneas como dice el tramo
	}{
		{"función de más de 4 KiB", "package a\n\nfunc Run() {\n" + strings.Repeat(long, 200) + "\treturn // fin\n}\n",
			[]string{"return // fin\n}"}, []string{"…"}, true},
		{"token en el cuerpo", "package a\n\nfunc Run() {\n\tuse(\"" + ghToken + "\")\n}\n",
			[]string{"use(\"••••••\")"}, []string{ghToken[4:]}, true},
		{"token en el comentario", "package a\n\n// Run usa " + ghToken + "\nfunc Run() {}\n",
			[]string{"// Run usa ••••••"}, []string{ghToken[4:]}, true},
		{"clave PEM de varias líneas", "package a\n\nfunc Run() {\n\tuse(`" + pemBegin + "\n" + pemLine + "\n" + pemTail + "\n" + pemEnd + "`)\n}\n",
			[]string{"••••••\n••••••\n" + pemEnd}, []string{pemLine, pemTail}, true},
		{"demasiadas claves", "package a\n\nfunc Run() {\n" + many + "}\n",
			[]string{tooManySecrets}, []string{"Q7R2M9T4"}, false},
	} {
		got, _ := Sources(Go, []byte(c.src), "Run", 0)
		if len(got) != 1 {
			t.Errorf("%s: %d definiciones", c.name, len(got))
			continue
		}
		x := got[0]
		for _, s := range c.has {
			if !strings.Contains(x.Text, s) {
				t.Errorf("%s: falta %q", c.name, s)
			}
		}
		for _, s := range c.lacks {
			if strings.Contains(x.Text, s) {
				t.Errorf("%s: sobra %q", c.name, s)
			}
		}
		if x.Cut {
			t.Errorf("%s: cortada", c.name)
		}
		if n := strings.Count(x.Text, "\n") + 1; c.lines && n != x.End-x.Start+1 {
			t.Errorf("%s: %d líneas para el tramo %d-%d", c.name, n, x.Start, x.End)
		}
	}
}

// La línea de una llamada no enseña el final de una clave PEM que acaba en ella.
func TestCallSitesMasking(t *testing.T) {
	for _, c := range []struct{ name, lang, src string }{
		{"Go", Go, "package a\n\nfunc Run() {\n\tuse(`" + pemBegin + "\n" + pemLine + "\n" + pemTail + "`, other())\n}\n"},
		{"JavaScript", JavaScript, "function run() {\n\tuse(`" + pemBegin + "\n" + pemLine + "\n" + pemTail + "`, other())\n}\n"},
	} {
		got, ok := callsIn(context.Background(), c.lang, []byte(c.src), func(n string) bool { return n == "other" })
		if !ok || len(got.calls) != 1 {
			t.Errorf("%s: %v %d llamadas", c.name, ok, len(got.calls))
			continue
		}
		if text := got.calls[0].text; !strings.Contains(text, "other()") || strings.Contains(text, pemTail) {
			t.Errorf("%s: línea %q", c.name, text)
		}
	}
}

// Sin plazo a media pregunta de «a qué llama», sale lo visto y se dice que está a medias, en vez de un fallo.
func TestCalleesOutOfTime(t *testing.T) {
	src := memSource(map[string]string{"a.go": "package a\n\nfunc Run() {\n\tone()\n}\n\nfunc one() {}\n"})
	for _, c := range []struct {
		name    string
		expired bool
		partial bool
	}{
		{"con plazo", false, false},
		{"plazo vencido tras la primera consulta", true, true},
	} {
		ctx, cancel := context.WithCancel(context.Background())
		one := src
		one.Defs = func(x context.Context, name string, limit int) ([]Def, error) {
			if c.expired && name != "Run" {
				cancel()
				return nil, context.Canceled
			}
			return src.Defs(x, name, limit)
		}
		got, err := Calls(ctx, one, CallQuery{Name: "Run", Callees: true})
		cancel()
		if err != nil || got.Partial != c.partial || got.Target == nil {
			t.Errorf("%s: %v %+v", c.name, err, got)
		}
	}
}
