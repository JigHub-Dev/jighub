package jigd

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
)

func TestLaPisadaSeReconoceYDiceSusArchivos(t *testing.T) {
	err := &Error{Op: "land", Code: "Clobber", Details: json.RawMessage(`{"reason":"likely_clobber","files":[{"path":"a.go","removed":120,"total":130,"kept_percent":7}]}`)}
	files, ok := ClobberOf(err)
	if !ok || !slices.Equal(files, []Clobbered{{Path: "a.go", Removed: 120, Total: 130, KeptPercent: 7}}) {
		t.Errorf("%v %+v", ok, files)
	}
	if _, ok := ClobberOf(&Error{Op: "land", Code: "Conflict"}); ok {
		t.Error("un choque no es una pisada")
	}
}

func TestLandMandaElFrenoYReplace(t *testing.T) {
	var got []map[string]any
	c := landingJigd(t, func(_ string, args map[string]any) (any, *Error) {
		got = append(got, args)
		return map[string]any{"landed": true, "tx": 8}, nil
	})
	in := LandInput{Project: "p", Base: 7, Files: []LandFile{{Path: "a.go", Content: []byte("a")}}}
	for _, replace := range [][]string{nil, {"a.go"}} {
		in.Replace, in.ClobberGuard = replace, replace != nil
		if _, err := c.Land(context.Background(), in); err != nil {
			t.Fatal(err)
		}
	}
	for _, field := range []string{"replace", "clobber_guard"} {
		if _, has := got[0][field]; has {
			t.Errorf("sin pedirlo no va %s: %v", field, got[0][field])
		}
	}
	if got[1]["clobber_guard"] != true {
		t.Errorf("clobber_guard: %v", got[1]["clobber_guard"])
	}
	if sent, _ := json.Marshal(got[1]["replace"]); string(sent) != `["a.go"]` {
		t.Errorf("replace: %s", sent)
	}
}

// jig contesta 409 a un choque, a una pisada y a una carpeta con trabajo sin entrar: manda el código, no el estado.
func TestUn409DeJigSeDistingueSuCodigo(t *testing.T) {
	for _, code := range []string{"Clobber", "Unlanded"} {
		err := decodeResponse("land", 409, []byte(`{"ok":false,"error":{"code":"`+code+`","message":"m"}}`), nil)
		if _, clash := ConflictOf(err); clash {
			t.Errorf("%s no es un choque", code)
		}
		if _, ok := ClobberOf(err); ok != (code == "Clobber") {
			t.Errorf("%s: %v", code, err)
		}
	}
}
