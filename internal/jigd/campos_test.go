package jigd

import (
	"encoding/json"
	"strings"
	"testing"
)

// Lo que decide jighub sale igual del campo de jig, con la frase en cualquier idioma, y de la frase de la 313.
func TestCamposDeJigYFrasesDeLa313(t *testing.T) {
	for want, pair := range map[string][2]Error{
		ReasonUnknownOp:     {{Code: "InvalidArgument", Message: "x", Details: []byte(`{"reason":"unknown_op"}`)}, {Code: "InvalidArgument", Message: "operación desconocida: foo"}},
		ReasonExists:        {{Code: "Conflict", Message: "x", Details: []byte(`{"reason":"exists"}`)}, {Code: "Conflict", Message: "ya existe un marcador v1"}},
		ReasonFixed:         {{Code: "Conflict", Message: "x", Details: []byte(`{"reason":"fixed"}`)}, {Code: "Conflict", Message: "un marcador fijo no se mueve"}},
		ReasonProtected:     {{Code: "Conflict", Message: "x", Details: []byte(`{"reason":"protected"}`)}, {Code: "Conflict", Message: "el marcador v1 está protegido"}},
		ReasonInvalidConfig: {{Code: "InvalidArgument", Message: "x", Details: []byte(`{"reason":"invalid_config","why":"bad key"}`)}, {Code: "InvalidArgument", Message: "el cambio a jig.toml no se acepta: bad key"}},
	} {
		for _, e := range pair {
			if got := e.Reason(); got != want {
				t.Errorf("%q %s: %q, se esperaba %q", e.Message, e.Details, got, want)
			}
			if want == ReasonInvalidConfig && !strings.HasSuffix(Plain(&e), "no se acepta: bad key") {
				t.Errorf("no dice por qué: %q", Plain(&e))
			}
		}
	}
	for _, e := range []Error{{Message: "x", Details: []byte(`{"reason":"missing_argument","argument":"folder"}`)}, {Message: "falta el argumento 'folder'"}} {
		e.Code, e.Op = "InvalidArgument", "land"
		if got := outdated(&e); !strings.Contains(got.Error(), "pide una carpeta de trabajo") {
			t.Errorf("%q: %v", e.Message, got)
		}
	}
	for in, want := range map[string]string{
		`{"op":"modify","note":"x","note_code":"mode_only"}`:                             NoteModeOnly,
		`{"op":"modify","note":"carpeta vacía"}`:                                         NoteEmptyDir,
		`{"op":"modify","note":"archivo demasiado grande para mostrar su diff"}`:         NoteTooLarge,
		`{"op":"modify","note":"sin diferencias de contenido (solo cambió el permiso)"}`: NoteNoDiff,
		`{"op":"add","note":"no differences","note_code":"no_diff"}`:                     "", // un archivo vacío
		`{"op":"modify","note":"otra cosa"}`:                                             "",
	} {
		var f FileDiff
		if err := json.Unmarshal([]byte(in), &f); err != nil || f.NoteCode != want {
			t.Errorf("%s: %q %v", in, f.NoteCode, err)
		}
	}
	for in, want := range map[string]bool{
		`{"said":["x","y"],"said_code":[null,"not_confirmed"]}`:         true,
		`{"said":["otra ejecución no lo confirma"]}`:                    true,
		`{"said":["otra ejecución no lo confirma"],"said_code":[null]}`: false,
		`{"said":["los dos comparten responsable"]}`:                    false,
	} {
		var h Held
		if err := json.Unmarshal([]byte(in), &h); err != nil || h.Says(SaidNotConfirmed) != want {
			t.Errorf("%s: %v %v", in, h.Says(SaidNotConfirmed), err)
		}
	}
}
