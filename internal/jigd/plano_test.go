package jigd_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"jighub/internal/authz"
	"jighub/internal/jigd"
)

// Lo que lee una persona no nombra alcances, operaciones ni códigos; la salida de la comprobación sí llega.
func TestPlainHidesTechnicalDetail(t *testing.T) {
	for _, code := range []string{"Forbidden", "Conflict", "Busy", "InvalidArgument", "NotFound", "Internal", jigd.CodeOutdated, "Nuevo"} {
		got := jigd.Plain(fmt.Errorf("al entrar: %w", &jigd.Error{Op: "land", Code: code, Message: "el token no tiene el alcance project:ana.app:land"}))
		for _, bad := range []string{"alcance", "token", "jigd", "land", code} {
			if strings.Contains(got, bad) {
				t.Errorf("%s: se ve %q en %q", code, bad, got)
			}
		}
		if got == "" {
			t.Errorf("%s: sin texto", code)
		}
	}
	for _, code := range []string{"Io", "QuotaExceeded"} { // al escribir, y con el archivo que marca el disco lleno
		full := fmt.Errorf("al entrar: %w", &jigd.Error{Op: "land", Code: code, Message: "no queda sitio", Details: []byte(`{"reason":"disk_full"}`)})
		if !errors.Is(full, authz.ErrDiskFull) || !strings.Contains(jigd.Plain(full), "disco") {
			t.Errorf("%s: el disco lleno se dice como otra cosa: %q", code, jigd.Plain(full))
		}
	}
	if errors.Is(&jigd.Error{Code: "Io", Message: "otro fallo"}, authz.ErrDiskFull) {
		t.Error("cualquier fallo de disco pasa por disco lleno")
	}
	if got := jigd.Plain(&jigd.Error{Code: "CheckFailed", Message: "FAIL TestSuma"}); !strings.Contains(got, "FAIL TestSuma") {
		t.Errorf("falta la salida de la comprobación: %q", got)
	}
	why := "el cambio a jig.toml no se acepta: jig.toml inválido: unknown variant `nunca`"
	if got := jigd.Plain(&jigd.Error{Code: "InvalidArgument", Message: why}); !strings.Contains(got, "unknown variant `nunca`") {
		t.Errorf("falta por qué no vale el jig.toml: %q", got)
	}
	if got := jigd.Plain(errors.New("pq: relation does not exist")); strings.Contains(got, "relation") {
		t.Errorf("se ve el error interno: %q", got)
	}
}
