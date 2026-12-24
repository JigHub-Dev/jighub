package escritura

import (
	"strings"
	"testing"

	"jighub/internal/reglaclaves"
)

func TestAddedSecret(t *testing.T) {
	key := "AKIA" + "Q7RXM2PL9KD4WZTN"
	if got := AddedSecret(reglaclaves.Rule{}, "a.go", []byte("x\n"), []byte("x\nk = "+key+"\n"), false); !strings.HasPrefix(got, "a.go, línea 2") || strings.Contains(got, key) {
		t.Fatalf("nueva: %q", got)
	}
	if got := AddedSecret(reglaclaves.Rule{}, "a.go", []byte(key), []byte("otra línea\n"+key), false); got != "" {
		t.Fatalf("ya estaba: %q", got)
	}
	if got := AddedSecret(reglaclaves.Rule{}, "secrets.json", nil, []byte("{}"), true); got == "" {
		t.Fatal("un nombre nuevo que suele guardar claves se avisa")
	}
	if got := AddedSecret(reglaclaves.Rule{}, "secrets.json", []byte("{}"), []byte("{ }"), false); got != "" {
		t.Fatalf("editarlo sin clave: %q", got)
	}
}

// En una clave privada cuenta el bloque entero: la cabecera es la misma en todas. Las claves de aquí son de mentira y se
// arman por trozos.
func TestAddedSecretBloqueDeClavePrivada(t *testing.T) {
	const (
		begin = "-----BEGIN RSA " + "PRIVATE KEY-----"
		end   = "-----END RSA " + "PRIVATE KEY-----"
	)
	one, two, three := strings.Repeat("Ab1+", 16), strings.Repeat("Cd2/", 16), strings.Repeat("Ef3=", 16)
	file := func(lines ...string) []byte { return []byte("antes\n" + strings.Join(lines, "\n") + "\ndespués\n") }
	whole := file(begin, one, two, end)
	json := func(body string) []byte { return []byte(`{"k": "` + begin + `\n` + body + `\n` + end + `\n", "n": 1}`) }

	for name, c := range map[string]struct{ old, now []byte }{
		"otra clave, misma cabecera": {whole, file(begin, three, three, end)},
		"una línea de dentro":        {whole, file(begin, one, three, end)},
		"una línea más":              {whole, file(begin, one, two, three, end)},
		"sin la línea de cierre":     {file(begin, one, two), file(begin, one, three)},
		"sin cierre, entre comillas": {file(`"`+begin+`\n" +`, `"`+one+`\n" +`), file(`"`+begin+`\n" +`, `"`+two+`\n" +`)},
		"sin cierre, con cabeceras":  {file("  "+begin, "  Proc-Type: 4,ENCRYPTED", "", "  "+one), file("  "+begin, "  Proc-Type: 4,ENCRYPTED", "", "  "+two)},
		"en una sola línea":          {json(one), json(two)},
		"la segunda de dos":          {file(begin, one, end, begin, two, end), file(begin, one, end, begin, three, end)},
	} {
		got := AddedSecret(reglaclaves.Rule{}, "llave.yaml", c.old, c.now, false)
		if !strings.HasPrefix(got, "llave.yaml, línea ") || strings.Contains(got, one) || strings.Contains(got, two) {
			t.Errorf("%s: %q", name, got)
		}
	}
	for name, c := range map[string]struct{ old, now []byte }{
		"se edita fuera del bloque": {whole, []byte("otra cosa\n" + strings.Replace(string(whole), "después", "luego", 1))},
		"se quita el bloque":        {whole, file("nada")},
		"solo cambian los finales":  {whole, []byte(strings.ReplaceAll(string(whole), "\n", "\r\n"))},
		"sin cierre, edita fuera":   {file(begin, one, "}", "x := 1"), file(begin, one, "}", "x := 2")},
		"solo la cabecera en texto": {file(`h := "`+begin+`"`, "if x {", "}"), file(`h := "`+begin+`"`, "if y {", "}")},
	} {
		if got := AddedSecret(reglaclaves.Rule{}, "llave.go", c.old, c.now, false); got != "" {
			t.Errorf("%s: %q", name, got)
		}
	}
}

// `.env.example` entra por su nombre, como en jig; su contenido se mira como el de cualquiera.
func TestEnvExample(t *testing.T) {
	for _, p := range []string{".env.example", "deploy/.ENV.Example"} {
		if reglaclaves.Today().AsksName(p) {
			t.Errorf("%s: se marcó por el nombre", p)
		}
		if no := ProposalSecrets(reglaclaves.Rule{}, []Change{{Path: p, Content: []byte("CLAVE=\n")}}, "", nil); no != nil {
			t.Errorf("%s: %+v", p, no)
		}
		key := []byte("CLAVE=" + "AKIA" + "Q7RXM2PL9KD4WZTN" + "\n")
		if ProposalSecrets(reglaclaves.Rule{}, []Change{{Path: p, Content: key}}, "", nil) == nil || AddedSecret(reglaclaves.Rule{}, p, nil, key, true) == "" {
			t.Errorf("%s: una clave dentro entró sin confirmar", p)
		}
	}
	if !reglaclaves.Today().AsksName(".env") || !reglaclaves.Today().AsksName(".env.local") || !reglaclaves.Today().AsksName("x/.env.example.local") {
		t.Error("los demás .env se siguen marcando")
	}
}
