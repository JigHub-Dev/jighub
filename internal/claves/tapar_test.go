package claves_test

import (
	"strings"
	"testing"

	"jighub/internal/claves"
)

// Las claves se arman aquí, falsas, para que ningún detector las vea escritas en el repositorio.
func TestRedact(t *testing.T) {
	token := "gh" + "p_" + strings.Repeat("Ab3dE7hJ9k", 4)[:36]
	pass := "Zq7!" + "mRv2#Lk9pTx4"
	for _, line := range []string{
		`const token = "` + token + `"`,
		"TOKEN=" + token,
		`const apiKey = "` + pass + `"`,
		"DB_PASSWORD=" + pass,
		"url = 'postgres://app:" + pass + "@db.acme.io/app'",
		// guardadas sin tapar y ya recortadas
		`const token = "` + token[:24] + "…",
		`const apiKey = "` + pass + "…",
		"url = 'postgres://app:" + pass + "…",
		"url = 'postgres://app:" + pass + "@dbpro…",
	} {
		got := claves.Redact(line)
		if !strings.Contains(got, claves.Mask) || strings.Contains(got, pass) || strings.Contains(got, token[4:20]) {
			t.Errorf("no se tapó: %q", got)
		}
		if claves.Redact(got) != got {
			t.Errorf("tapar dos veces cambia %q", got)
		}
	}
	two := `secret := "` + pass + `"; other := "` + token + `"`
	if got, want := claves.Redact(two), `secret := "`+claves.Mask+`"; other := "`+claves.Mask+`"`; got != want {
		t.Errorf("dos en una línea: %q", got)
	}
	for _, line := range []string{"", "func (s *Server) Start(a int) error", "const MaxFile = 1 << 20", `password = os.Getenv("DB_PASSWORD")`, "def buscar(q)…"} {
		if got := claves.Redact(line); got != line {
			t.Errorf("tapó de más: %q → %q", line, got)
		}
	}
}
