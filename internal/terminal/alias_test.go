package terminal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLosAliasPropios(t *testing.T) {
	x := nuevoEspia(t, "a")
	cfg := conSesiones(t, x)
	fuera := t.TempDir()
	va := func(args ...string) (int, string, string) { return correrEn(cfg, fuera, args...) }

	if code, _, errs := va("alias", "poner", "mios", "issues o/p"); code != salidaBien {
		t.Fatalf("poner: %d %s", code, errs)
	}
	if code, _, errs := va("alias", "poner", "ver", "--", "issue", "ver", "o/p"); code != salidaBien {
		t.Fatalf("poner con «--»: %d %s", code, errs)
	}
	nada(t, "poner no habla con el servidor", x)

	va("mios")
	x.solo(t, "el alias corre su orden", &espia{token: "ninguno"})
	va("ver", "7") // lo de detrás se añade
	x.solo(t, "con argumentos", &espia{token: "ninguno"})

	code, out, _ := va("alias", "lista")
	if code != salidaBien || !strings.Contains(out, "mios = issues o/p") || !strings.Contains(out, "ver = issue ver o/p") {
		t.Errorf("lista: %d %s", code, out)
	}
	if code, out, errs := va("ayuda", "mios"); code != salidaBien || !strings.Contains(out, "es tu alias de: jh issues o/p") {
		t.Errorf("ayuda de un alias: %d %s %s", code, out, errs)
	}

	for _, mal := range [][]string{
		{"alias", "poner", "issues", "propuestas o/p"}, // taparía una orden
		{"alias", "poner", "issue", "issues o/p"},      // taparía un grupo
		{"alias", "poner", "ayuda", "issues o/p"},
		{"alias", "poner", "x", "mios"}, // un alias no lleva a otro
		{"alias", "poner", "x", "no-es-nada"},
		{"alias", "poner", "Con Espacio", "issues o/p"},
	} {
		if code, _, errs := va(mal...); code != salidaUso {
			t.Errorf("%v: %d %s", mal, code, errs)
		}
	}

	if code, _, errs := va("alias", "quitar", "mios"); code != salidaBien {
		t.Fatalf("quitar: %d %s", code, errs)
	}
	if code, _, _ := va("mios"); code != salidaUso {
		t.Errorf("quitado sigue: %d", code)
	}
	if code, _, _ := va("alias", "quitar", "mios"); code != salidaNoExiste {
		t.Errorf("quitar lo que no hay: %d", code)
	}
}

// Ni un archivo del proyecto pone alias, ni uno guardado a mano tapa una orden o encadena otro.
func TestLosAliasSoloSonLosDeLaPersonaYNoTapan(t *testing.T) {
	x := nuevoEspia(t, "a")
	cfg, proyecto := conSesiones(t, x), t.TempDir()
	escribir(t, filepath.Join(proyecto, archivoAlias), []byte(`{"pon":["issues","o/p"]}`), 0o644)
	if code, _, _ := correrEn(cfg, proyecto, "pon"); code != salidaUso {
		t.Errorf("leyó un alias del proyecto: %d", code)
	}
	nada(t, "alias del proyecto", x)

	if err := os.WriteFile(filepath.Join(cfg, archivoAlias), []byte(`{"issues":["propuestas","o/p"],"a":["b"],"b":["a"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := correrEn(cfg, proyecto, "a"); code != salidaUso {
		t.Errorf("un alias que lleva a otro: %d %s", code, errs)
	}
	nada(t, "encadenado", x)
	if code, out, errs := correrEn(cfg, proyecto, "ayuda", "issues"); code != salidaBien || strings.Contains(out, "tu alias") {
		t.Errorf("un alias tapó una orden: %d %s %s", code, out, errs)
	}
}
