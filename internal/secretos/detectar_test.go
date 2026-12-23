package secretos

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// Las claves de estas pruebas son inventadas y se arman a trozos: en el archivo no queda ninguna que parezca de verdad.
const body36 = "a1B2c3D4e5F6g7H8i9J0k1L2m3N4o5P6q7R8"

var (
	begin = "-----BEGIN RSA " + "PRIVATE KEY-----"
	end   = "-----END RSA " + "PRIVATE KEY-----"
	body  = strings.Repeat("Ab1+", 16)
)

func kinds(found []Hallazgo) (out []string) {
	for _, h := range found {
		out = append(out, fmt.Sprintf("%s:%d", h.Tipo, h.Linea))
	}
	return out
}

func TestDetectar(t *testing.T) {
	pass := "Vq7#mLp2" + "Zx9!rTy4Wb"
	cases := []struct {
		name, path, text string
		want             []string
	}{
		{"aws", "a.go", "x\nk = " + "AKIA" + "Q7RXM2PL9KD4WZTN", []string{"aws:2"}},
		{"gitlab", "a.go", "glp" + "at-" + body36, []string{"gitlab:1"}},
		{"contraseña", "a.go", "a\nb\ndbPassword := \"" + pass + "\"", []string{"password:3"}},
		{"env", ".env.production", "A=1\nAPI_KEY=" + pass[:8] + "Qw8Rt2Lm\r\n", []string{"password:2"}},
		{"un token en un .env cuenta una vez", ".env", "GITHUB_TOKEN=gh" + "p_" + body36, []string{"github:1"}},
		{"una contraseña que es un token, una vez", "a.go", `apiKey = "gh` + "p_" + body36 + `"`, []string{"github:1"}},
		{"clave privada", "k.txt", "a\n" + begin + "\n" + body + "\n" + end, []string{"private-key:2"}},
		{"sangrada en YAML", "k.yml", "key: |\n  " + begin + "\n  " + body + "\n  " + end, []string{"private-key:2"}},
		{"trozos entre comillas", "k.go", "k := \"" + begin + "\\n\" +\n\t\"" + body + "\\n\" +\n\t\"" + end + "\"", []string{"private-key:1"}},
		{"en JSON", "k.json", `{"k":"` + begin + `\n` + body + `\n` + end + `\n"}`, []string{"private-key:1"}},
		{"cabecera sola", "a.go", `if strings.HasPrefix(s, "` + begin + `") {`, nil},
		{"cabecera y cierre en el código", "a.go", "const begin = \"" + begin + "\"\nconst end = \"" + end + "\"", nil},
		{"relleno", "a.go", "gh" + "p_" + strings.Repeat("x", 36), nil},
		{"ejemplo de AWS", "a.go", "AKIA" + "IOSFODNN7EXAMPLE", nil},
		{"token en escalera", "a_test.go", "gh" + "p_" + "0123456789" + "abcdefghij" + "ABCDEFGHIJ" + "klmnop", nil},
		{"token que se repite", "a_test.go", "jh_" + "scim_" + strings.Repeat("acme", 10), nil},
		{"contraseña de prueba", "a_test.go", `password := "` + pass + `"`, nil},
		{"contraseña en la documentación", "docs/a.go", `password := "` + pass + `"`, nil},
		{"nombre de otra cosa", "a.go", `secretName = "prod/database/password-v2"`, nil},
	}
	for _, c := range cases {
		if got := kinds(Detectar(c.path, []byte(c.text))); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, se esperaba %v", c.name, got, c.want)
		}
	}
}

func TestHallazgoNoLlevaElValor(t *testing.T) {
	found := Detectar("a.go", []byte("gh"+"p_"+body36))
	if len(found) != 1 || found[0].Nombre() != "Token de GitHub" || found[0].Parece() != "un token de GitHub" {
		t.Fatalf("%+v", found)
	}
	if got := fmt.Sprintf("%#v %v", found, found[0]); strings.Contains(got, body36[:8]) {
		t.Errorf("enseña el valor: %s", got)
	}
}

func TestNuevos(t *testing.T) {
	key := "AKIA" + "Q7RXM2PL9KD4WZTN"
	other := strings.Repeat("Cd2/", 16)
	file := func(inside string) []byte { return []byte("a\n" + begin + "\n" + inside + "\n" + end + "\nz\n") }
	if got := Nuevos("a.go", []byte(key), []byte("otra\n"+key)); got != nil {
		t.Errorf("ya estaba: %v", got)
	}
	if got := kinds(Nuevos("a.go", nil, []byte(key))); !slices.Equal(got, []string{"aws:1"}) {
		t.Errorf("archivo nuevo: %v", got)
	}
	if got := kinds(Nuevos("a.go", file(body), file(other))); !slices.Equal(got, []string{"private-key:2"}) {
		t.Errorf("otra clave con la misma cabecera: %v", got)
	}
	if got := Nuevos("a.go", file(body), []byte(strings.ReplaceAll(string(file(body)), "\n", "\r\n"))); got != nil {
		t.Errorf("solo cambian los finales: %v", got)
	}
}

func TestBuscarConTope(t *testing.T) {
	text := strings.Repeat("AKIA"+"Q7RXM2PL9KD4WZTN\n", 5)
	lower, n := "", 0
	full := Por("aws").Buscar("a", text, 3, &lower, func(int, int) bool { n++; return true })
	if !full || n != 3 {
		t.Errorf("%v %d", full, n)
	}
}
