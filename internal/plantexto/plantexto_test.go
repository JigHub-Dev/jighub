package plantexto

import (
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	plan, problems := Parse("# Exportar a PDF\r\n> Desde la ficha.\r\n\r\n- [ ] [api] Endpoint a\\|b | carpetas: internal/api, docs | talla: Mediana | texto: Devuelve el PDF\r\n" +
		"Botón | tras: api | etiquetas: buen primer cambio, mejora\r\nDocumentar | tras: 1 2, api | necesita: go | nivel: medio | prioridad: alta\r\n")
	if len(problems) != 0 {
		t.Fatal(problems)
	}
	want := Plan{Title: "Exportar a PDF", Body: "Desde la ficha.", Tasks: []Task{
		{Line: 4, ID: "api", Title: "Endpoint a|b", Body: "Devuelve el PDF", Folders: []string{"internal/api", "docs"}, Size: "mediana"},
		{Line: 5, ID: "2", Title: "Botón", BlockedBy: []string{"api"}, Labels: []string{"buen primer cambio", "mejora"}},
		{Line: 6, ID: "3", Title: "Documentar", BlockedBy: []string{"api", "2"}, Needs: []string{"go"}, Level: "medio", Priority: "alta"},
	}}
	if !reflect.DeepEqual(plan, want) {
		t.Errorf("leído:\n%+v\nse esperaba:\n%+v", plan, want)
	}
	if got := strings.Join(plan.Tasks[2].QueueKeys(), " "); got != "prioridad necesita nivel" {
		t.Errorf("datos de cola: %q", got)
	}
}

func TestParseDiceLaLinea(t *testing.T) {
	for text, want := range map[string]string{
		"":                             "una por línea",
		"# A\n# B\nUno":                "Línea 2: el título",
		"Uno\nDos | talal: grande":     "Línea 2: «talal: grande» no es un dato",
		"Uno | o: x":                   "Línea 1: «o: x» no es un dato",
		"Uno | talla:":                 "Línea 1: «talla:» no dice nada",
		"Uno | tras: 2 | tras: 2\nDos": "Línea 1: «tras» está dos veces",
		"[en curso] Uno":               "Línea 1: el nombre entre corchetes",
		"[a]":                          "Línea 1: falta el título",
		"[a] Uno\n[a] Dos":             "Línea 2: el nombre «a» está repetido",
		"Uno\nDos | tras: tres":        "Línea 2: depende de «tres»",
		"Uno | tras: 1":                "Línea 1: depende de sí misma",
		"[a] A | tras: b\n[b] B | tras: a\nC | tras: a": "líneas 1, 2 se esperan",
	} {
		_, problems := Parse(text)
		var got []string
		for _, p := range problems {
			got = append(got, p.String())
		}
		if !strings.Contains(strings.Join(got, "\n"), want) {
			t.Errorf("%q: falta %q en %q", text, want, got)
		}
	}
}
