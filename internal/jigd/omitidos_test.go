package jigd

import (
	"os"
	"testing"
)

func TestShowDropsFillerOfOmitted(t *testing.T) {
	// Respuesta real de `show` de un cambio subido con jig sin motivo ni notas.
	raw, err := os.ReadFile("testdata/show_declarado_omitido.json")
	if err != nil {
		t.Fatal(err)
	}
	var s Show
	if err := unmarshalResult(raw, &s); err != nil {
		t.Fatal(err)
	}
	if !s.Declared() || !s.Omits(OmittedMotive) || !s.Omits(OmittedNotes) {
		t.Fatalf("declarado u omitidos mal leídos: %+v", s.Record)
	}
	if s.Motive != "" || s.AgentSays.Motive != "" || s.HasNotes || s.AgentSays.Notes != nil {
		t.Fatalf("queda relleno: motivo %q y %q, has_notes %v, notas %+v", s.Motive, s.AgentSays.Motive, s.HasNotes, s.AgentSays.Notes)
	}
	if s.Task != "tarea" || s.AgentSays.Task != "tarea" {
		t.Fatalf("la tarea publicada se perdió: %q y %q", s.Task, s.AgentSays.Task)
	}
	if s.ListedMotive() != "motivo no publicado" {
		t.Fatalf("aviso: %q", s.ListedMotive())
	}
}

func TestLogDropsFillerOnlyWhenDeclared(t *testing.T) {
	raw := []byte(`{"records":[
		{"tx":2,"motive":"motivo no publicado","task":"no publicado","has_notes":true},
		{"tx":1,"motive":"motivo no publicado","task":"no publicado","has_notes":true,
		 "declared_origin":{"project_id":"p"},"omitted":["reason","task","notes"]}]}`)
	var page LogPage
	if err := unmarshalResult(raw, &page); err != nil {
		t.Fatal(err)
	}
	if r := page.Records[0]; r.Motive != "motivo no publicado" || r.Task != "no publicado" || !r.HasNotes {
		t.Fatalf("un cambio de aquí no se toca: %+v", r)
	}
	if r := page.Records[1]; r.Motive != "" || r.Task != "" || r.HasNotes {
		t.Fatalf("queda relleno: %+v", r)
	}
}
