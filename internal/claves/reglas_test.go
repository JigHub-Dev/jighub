package claves

import (
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Las claves de estas pruebas son inventadas y se arman aquí a trozos: en el archivo no queda ninguna que parezca de verdad.
const body36 = "a1B2c3D4e5F6g7H8i9J0k1L2m3N4o5P6q7R8"

var (
	fakeGitHub = "gh" + "p_" + body36
	fakeAWS    = "AKIA" + "Q7RXM2PL9KD4WZTN"
	fakeSecret = "Vq7#mLp2" + "Zx9!rTy4Wb"
)

func TestScanEncuentraCadaTipo(t *testing.T) {
	pem := "-----BEGIN " + "PRIVATE KEY-----\n" + strings.Repeat(body36+"\n", 2) + "-----END PRIVATE KEY-----\n"
	cases := []struct{ name, path, text, rule string }{
		{"github", "a.go", `t := "` + fakeGitHub + `"`, "github"},
		{"aws", "a.py", "key = " + fakeAWS, "aws"},
		{"stripe", "a.js", "sk_" + "live_" + body36, "stripe"},
		{"jighub", "a.sh", "TOKEN=jh_" + "pat_" + body36, "jighub"},
		{"pem", "k.pem", pem, "private-key"},
		{"pem en json", "k.json", `{"k":"` + strings.ReplaceAll(pem, "\n", `\n`) + `"}`, "private-key"},
		{"base de datos", "c.yml", "url: postgres://app:" + fakeSecret[:6] + "K9q@db.interno.empresa.com:5432/x", "db-url"},
		{"contraseña", "c.go", `dbPassword := "` + fakeSecret + `"`, "password"},
		{"env", ".env", "API_KEY=" + fakeSecret[:8] + "Qw8Rt2Lm\n", "password"},
	}
	for _, c := range cases {
		got := Scan(c.path, []byte("primera línea\n"+c.text))
		if len(got) != 1 || got[0].Rule != c.rule || got[0].Line < 2 {
			t.Errorf("%s: %v, se esperaba una de %q en la línea 2 o más", c.name, got, c.rule)
		}
	}
}

func TestScanNoAvisaDeLoQueNoEsUnaClave(t *testing.T) {
	cases := []struct{ name, path, text string }{
		{"relleno", "a.go", `t := "gh` + `p_` + strings.Repeat("x", 36) + `"`},
		{"ejemplo de AWS", "a.py", "AKIA" + "IOSFODNN7EXAMPLE"},
		{"variable", "a.js", `password = "${DB_PASSWORD}"`},
		{"nombre de otra cosa", "a.go", `secretName = "prod/database/password-v2"`},
		{"identificador", "a.go", `apiKey := "settings.auth.api_key_header"`},
		{"base local", "c.yml", "postgres://app:" + fakeSecret[:6] + "K9q@localhost:5432/x"},
		{"servicio de compose", "c.yml", "postgres://app:" + fakeSecret[:6] + "K9q@db:5432/x"},
		{"contraseña de prueba", "pkg/a_test.go", `password := "` + fakeSecret + `"`},
		{"documentación", "README.md", `password: "` + fakeSecret + `"`},
		{"texto corto", "a.go", `password := "hola"`},
		{"binario", "a.bin", fakeGitHub + "\x00"},
		{"enorme", "a.txt", fakeGitHub + strings.Repeat(" ", MaxFile)},
	}
	for _, c := range cases {
		if got := Scan(c.path, []byte(c.text)); len(got) != 0 {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestElValorNoSaleDelPaquete(t *testing.T) {
	m := Scan("a.go", []byte(fakeGitHub))
	if len(m) != 1 {
		t.Fatalf("%v", m)
	}
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x"} {
		for _, got := range []string{fmt.Sprintf(verb, m[0]), fmt.Sprintf(verb, m), fmt.Sprintf(verb, &m[0])} {
			if strings.Contains(got, body36[:8]) || strings.Contains(got, fmt.Sprintf("%x", body36[:8])) {
				t.Errorf("%s enseña el valor: %s", verb, got)
			}
		}
	}
	if h := m[0].Hint(); h != "gh"+"p_…"+body36[len(body36)-4:] {
		t.Errorf("pista %q", h)
	}
	pass := Scan("c.go", []byte(`password := "`+fakeSecret+`"`))
	if len(pass) != 1 || pass[0].Hint() != "" {
		t.Errorf("una contraseña no lleva pista: %v", pass)
	}
}

func TestHuellaDependeDeLaClaveYDelProyecto(t *testing.T) {
	m := Scan("a.go", []byte(fakeGitHub))[0]
	a, b := uuid.New(), uuid.New()
	k1, k2 := Key([]byte("una")), Key([]byte("otra"))
	base := string(m.Fingerprint(k1, a))
	if base != string(m.Fingerprint(k1, a)) || base == string(m.Fingerprint(k2, a)) || base == string(m.Fingerprint(k1, b)) {
		t.Error("la huella tiene que ser estable y cambiar con la clave y con el proyecto")
	}
}

func TestParseSource(t *testing.T) {
	for _, c := range []struct {
		in       string
		from, to uint64
		ok       bool
	}{
		{"p3@4", 4, 4, true}, {"p3@2..p3@5", 2, 5, true}, {"p3@5..p3@2", 0, 0, false}, {"p3@2..p4@5", 0, 0, false}, {"p3", 0, 0, false},
	} {
		_, from, to, ok := parseSource(c.in)
		if ok != c.ok || ok && (from != c.from || to != c.to) {
			t.Errorf("%s: %d %d %v", c.in, from, to, ok)
		}
	}
}
