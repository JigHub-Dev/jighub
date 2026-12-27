package main

import (
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// La lista de creaciones que se repiten con su Idempotency-Key está copiada en `jh` y en los tres SDK. Aquí se comprueba que
// las cuatro dicen lo mismo, que cada entrada es un POST que admite la clave y que no queda fuera ningún POST que responda 201.

var copiasDeCreaciones = []struct{ archivo, desde, hasta string }{
	{"internal/terminal/red.go", "var creaciones = []string{", "\n}"},
	{"sdk/go/jighub/idempotency.go", "var creations = []string{", "\n}"},
	{"sdk/typescript/src/idempotency.ts", "const CREATIONS = [", "\n]"},
	{"sdk/python/jighub/idempotency.py", "_CREATIONS = (", "\n)"},
}

const (
	esSubida = "sube un archivo: no pasa por la memoria de claves"
	// `move` y `restore` sin `base_tx` leen la punta, que ya trae el primer envío: repetidos responden un error y no lo mismo.
	leeLaPunta = "repetido tras haber entrado no contesta lo de la primera vez"
)

// sinRepetir son los POST que responden 201 y a propósito no se repiten solos, con el porqué.
var sinRepetir = map[string]string{
	"projects/*/*/changes/*/analysis/coverage":   esSubida,
	"projects/*/*/changes/*/analysis/junit":      esSubida,
	"projects/*/*/changes/*/analysis/sarif":      esSubida,
	"projects/*/*/issue-images":                  esSubida,
	"projects/*/*/issue-imports":                 esSubida,
	"projects/*/*/move":                          leeLaPunta,
	"projects/*/*/proposals/*/analysis/coverage": esSubida,
	"projects/*/*/proposals/*/analysis/junit":    esSubida,
	"projects/*/*/proposals/*/analysis/sarif":    esSubida,
	"projects/*/*/proposals/import":              "repetirla no duplica: responde con la que ya hay",
	"projects/*/*/releases/*/assets/*":           esSubida,
	"projects/*/*/replace":                       "trata la clave como /commits, pero el OpenAPI no la anuncia y ningún SDK la repite",
	"projects/*/*/restore":                       leeLaPunta,
	"projects/*/*/wiki/images":                   esSubida,
}

var (
	elementoRE = regexp.MustCompile(`(?m)^\s*"([^"]+)",?\s*$`)
	trozoRE    = regexp.MustCompile(`\{[^}]*\}`)
)

// creacionesDe lee una de las copias, ordenada. Falla si no la encuentra: una lista movida no se queda sin mirar.
func creacionesDe(t *testing.T, archivo, desde, hasta string) []string {
	t.Helper()
	raw, err := os.ReadFile("../../" + archivo)
	if err != nil {
		t.Fatal(err)
	}
	_, resto, empieza := strings.Cut(string(raw), desde)
	lista, _, acaba := strings.Cut(resto, hasta)
	var out []string
	for _, m := range elementoRE.FindAllStringSubmatch(lista, -1) {
		out = append(out, m[1])
	}
	if !empieza || !acaba || len(out) == 0 {
		t.Fatalf("%s: no encuentro la lista que empieza en %q", archivo, desde)
	}
	slices.Sort(out)
	return out
}

func TestCreacionesIgualesEnJhYEnLosSDK(t *testing.T) {
	primera := copiasDeCreaciones[0]
	jh := creacionesDe(t, primera.archivo, primera.desde, primera.hasta)
	for _, c := range copiasDeCreaciones {
		lista := creacionesDe(t, c.archivo, c.desde, c.hasta)
		if len(slices.Compact(slices.Clone(lista))) != len(lista) {
			t.Errorf("%s: hay entradas repetidas", c.archivo)
		}
		for _, r := range jh {
			if !slices.Contains(lista, r) {
				t.Errorf("%s: falta %q, que está en %s", c.archivo, r, primera.archivo)
			}
		}
		for _, r := range lista {
			if !slices.Contains(jh, r) {
				t.Errorf("%s: falta %q, que está en %s", primera.archivo, r, c.archivo)
			}
		}
	}
}

// Las otras tres copias son iguales a la de `jh` (la prueba de arriba): basta con mirar esta contra la especificación.
func TestCreacionesContraLaEspecificacion(t *testing.T) {
	raw, err := specJSON()
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Paths map[string]struct {
			Post *struct {
				Parameters []struct{ Name, In string }
				Responses  map[string]json.RawMessage
			}
		}
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	admiten, crean := map[string]bool{}, map[string]bool{}
	for ruta, item := range doc.Paths {
		if item.Post == nil {
			continue
		}
		patron := trozoRE.ReplaceAllString(strings.TrimPrefix(ruta, "/api/v1/"), "*")
		for _, p := range item.Post.Parameters {
			if p.In == "header" && p.Name == "Idempotency-Key" {
				admiten[patron] = true
			}
		}
		if _, ok := item.Post.Responses["201"]; ok {
			crean[patron] = true
		}
	}
	primera := copiasDeCreaciones[0]
	lista := creacionesDe(t, primera.archivo, primera.desde, primera.hasta)
	for _, r := range lista {
		if !admiten[r] {
			t.Errorf("%q está en las listas de creaciones y su POST no existe o no admite Idempotency-Key", r)
		}
	}
	for r := range crean {
		_, excluida := sinRepetir[r]
		switch esta := slices.Contains(lista, r); {
		case esta && excluida:
			t.Errorf("%q está a la vez en las listas de creaciones y en sinRepetir", r)
		case !esta && !excluida:
			t.Errorf("POST /api/v1/%s responde 201 y no está en las listas de creaciones (jh y los tres SDK) ni en sinRepetir", r)
		}
	}
	for r := range sinRepetir {
		if !crean[r] {
			t.Errorf("sinRepetir: %q ya no es un POST que responda 201", r)
		}
	}
}
