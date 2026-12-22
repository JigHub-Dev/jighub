package tasks_test

import (
	"encoding/base64"
	"strings"
	"testing"

	"jighub/internal/tasks"
)

func TestTapadoDeSecretos(t *testing.T) {
	const token = "s3cr3to-de-prueba"
	const clave = "primera-linea-larga\nsegunda-linea-larga\n}"
	m := tasks.NewMasker(map[string]string{"TOKEN": token, "CLAVE": clave})
	for name, in := range map[string]string{
		"literal":          "usando " + token + " ahora",
		"una línea de dos": "leí segunda-linea-larga del archivo",
		"base64":           base64.StdEncoding.EncodeToString([]byte(token)),
		"base64 con salto": base64.StdEncoding.EncodeToString([]byte(token + "\n")),
	} {
		got := m.MaskString(in)
		if !strings.Contains(got, "***") || strings.Contains(got, token) || strings.Contains(got, "segunda-linea") {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := m.MaskString("una llave } suelta"); got != "una llave } suelta" {
		t.Errorf("una línea corta del secreto no tapa: %q", got)
	}
	if !m.Contains([]byte("x"+token+"y")) || m.Contains([]byte("nada que ver")) {
		t.Error("Contains")
	}
}

func TestTapadoDeSecretosQueSeSolapan(t *testing.T) {
	m := tasks.NewMasker(map[string]string{"A": "abcdefgh12", "B": "12345678zz"})
	if got := m.MaskString("x abcdefgh12345678zz y"); got != "x *** y" {
		t.Errorf("quedó a la vista parte de un secreto: %q", got)
	}
}

// Una clave guardada con su salto final también se tapa cuando sale sin él.
func TestTapadoSinElSaltoFinal(t *testing.T) {
	const key = "-----BEGIN CLAVE-----\nQUJDREVGR0hJSktMTU5P\nZZ\n-----END CLAVE-----"
	m := tasks.NewMasker(map[string]string{"CLAVE": key + "\n", "UNA": "token-de-una-linea\n"})
	for _, in := range []string{"x " + key + " y", "x token-de-una-linea y"} {
		out := string(m.Mask([]byte(in)))
		for _, leak := range []string{"ZZ", "token-de-una-linea", "BEGIN CLAVE"} {
			if strings.Contains(out, leak) {
				t.Fatalf("se ve %q en %q", leak, out)
			}
		}
	}
}
