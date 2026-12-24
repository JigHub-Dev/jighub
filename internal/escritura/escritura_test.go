package escritura

import (
	"errors"
	"strings"
	"testing"

	"jighub/internal/jigd"
	"jighub/internal/proposals"
)

func TestLimitsFor(t *testing.T) {
	jig := jigd.LandLimits{MaxFiles: 5000, MaxBytes: 90 << 20, MaxFileBytes: 10 << 20}
	if l := LimitsFor(jig, true); l.Files != MaxFiles || l.Bytes != MaxTotal || l.FileBytes != MaxTotal {
		t.Fatalf("directo: %+v", l)
	}
	if l := LimitsFor(jig, false); l.FileBytes != proposals.MaxFileBytes {
		t.Fatalf("propuesta: %+v", l)
	}
	if l := LimitsFor(jigd.LandLimits{MaxFiles: 1000, MaxBytes: 3 << 20, MaxFileBytes: 3 << 20}, true); l.Bytes != 3<<20 || l.FileBytes != 3<<20 {
		t.Fatalf("jigd sin blob_put: %+v", l)
	}
}

func TestCheck(t *testing.T) {
	lim := Limits{Files: 3, Bytes: 10, FileBytes: 8}
	ok := func(changes ...Change) *Request { return &Request{Base: 1, Motive: " x ", Changes: changes} }
	code := func(err error) string {
		var no *Refusal
		if !errors.As(err, &no) {
			return ""
		}
		return no.Code
	}
	w := func(p, c string) Change { return Change{Path: p, Content: []byte(c)} }
	del := func(p string) Change { return Change{Path: p, Delete: true} }

	for _, c := range []struct {
		name string
		req  *Request
		want string
	}{
		{"vale", ok(w("a/b.txt", "hola"), del("node_modules/x.js")), ""},
		{"cambio de mayúsculas", ok(del("A.md"), w("a.md", "x")), ""},
		{"dos que solo difieren en mayúsculas", ok(w("A.md", "x"), w("a.md", "x")), "invalid_paths"},
		{"archivo y carpeta", ok(w("a", "x"), w("a/b", "x")), "invalid_paths"},
		{"jig.toml con otras mayúsculas", ok(w("JIG.toml", "x")), "invalid_paths"},
		{"jig.toml dentro", ok(del("sub/jig.toml")), "invalid_paths"},
		{"borrar con espacio", ok(del("a.txt ")), "invalid_paths"},
		{"demasiados", ok(w("a", ""), w("b", ""), w("c", ""), w("d", "")), "too_many_files"},
		{"archivo grande", ok(w("a", "123456789")), "too_large"},
		{"total grande", ok(w("a", "123456"), w("b", "123456")), "too_large"},
		{"nombre de secreto", ok(w("secrets.yaml", "x")), "possible_secret"},
		{"archivo de claves", ok(w("a/.env", "x")), "invalid_paths"},
		{"borrar un archivo de claves", ok(del("id_rsa")), ""},
		{"motivo de dos líneas", &Request{Base: 1, Motive: "a\nb", Changes: []Change{w("a", "x")}}, "invalid"},
		{"sin base", &Request{Motive: "a", Changes: []Change{w("a", "x")}}, "base_required"},
		{"motivo con un carácter que no se admite", &Request{Base: 1, Motive: "a\x00b", Changes: []Change{w("a", "x")}}, "invalid"},
		{"notas con un carácter que no se admite", &Request{Base: 1, Motive: "a", Notes: "\x00", Changes: []Change{w("a", "x")}}, "invalid"},
	} {
		if got := code(c.req.Check(lim)); got != c.want {
			t.Errorf("%s: %q, quería %q", c.name, got, c.want)
		}
	}
	allowed := ok(w("secrets.yaml", "x"))
	allowed.AllowSecrets = []string{"secrets.yaml"}
	if err := allowed.Check(lim); err != nil {
		t.Errorf("secreto confirmado: %v", err)
	}
	// Lo que jig no deja entrar falla a la primera y no se ofrece confirmarlo, ni confirmándolo.
	blocked := ok(w("id_rsa", "x"), w(".env", "A=1"))
	blocked.AllowSecrets = []string{"id_rsa", ".env"}
	var no *Refusal
	if err := blocked.Check(lim); !errors.As(err, &no) || no.Code != "invalid_paths" || len(no.Problems) != 2 || len(no.Paths) != 0 ||
		!strings.Contains(no.Msg, "tampoco confirmándolo") || !strings.Contains(no.Problems[1].Why, ".env.example") {
		t.Errorf("archivo de claves: %v", err)
	}
}

func TestSecretoPorLinea(t *testing.T) {
	head := []byte("a\r\nb\n-----BEGIN RSA " + "PRIVATE KEY-----\n" + strings.Repeat("Ab1+", 16) + "\n")
	if line, kind := SecretLine("a.txt", head); line != 3 || kind != "una clave privada" {
		t.Errorf("%d %q", line, kind)
	}
	if line, _ := SecretLine("a.go", []byte("package a\n")); line != 0 {
		t.Errorf("línea %d sin secreto", line)
	}
}

// El «no» por un secreto dice archivo y línea y qué hacer con uno ya filtrado, y nunca el valor.
func TestSecretoDiceDondeSinValor(t *testing.T) {
	value := "AKIA" + "Q7RXM2PL9KD4WZTN"
	req := &Request{Base: 1, Motive: "x", Changes: []Change{{Path: "a.go", Content: []byte("package a\n\nconst k = \"" + value + "\"\n")}}}
	var no *Refusal
	if err := req.Check(Limits{Files: 3, Bytes: 1 << 20, FileBytes: 1 << 20}); !errors.As(err, &no) || no.Code != "possible_secret" {
		t.Fatalf("%v", err)
	}
	for _, want := range []string{"a.go, línea 3", "revócalo", "allow_secrets", "--permitir-secretos"} {
		if !strings.Contains(no.Msg, want) {
			t.Errorf("falta %q en %q", want, no.Msg)
		}
	}
	if strings.Contains(no.Msg, value) {
		t.Errorf("el mensaje lleva el valor")
	}
}
