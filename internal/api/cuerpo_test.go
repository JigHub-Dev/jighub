package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"
)

func TestCuerpoMalFormadoDiceQuePasa(t *testing.T) {
	type file struct {
		Path string `json:"path"`
	}
	type input struct {
		Tag   string `json:"tag"`
		Tx    uint64 `json:"tx,omitempty"`
		Files []file `json:"files,omitempty"`
	}
	send := func(body, contentType string, rules bodyRules) (bool, int, string, string, bodyDetails) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/api/v1/x", strings.NewReader(body))
		if contentType != "" {
			r.Header.Set("Content-Type", contentType)
		}
		w := httptest.NewRecorder()
		var in input
		if readBody(w, r, &in, rules) {
			return true, 0, "", "", bodyDetails{}
		}
		var out struct {
			Error struct {
				Code    string      `json:"code"`
				Message string      `json:"message"`
				Details bodyDetails `json:"details"`
			} `json:"error"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatalf("respuesta ilegible: %v: %s", err, w.Body.String())
		}
		return false, w.Code, out.Error.Code, out.Error.Message, out.Error.Details
	}
	strict := bodyRules{max: 1 << 20, strict: true}
	long := `{"files":[` + strings.Repeat("{},\n", 30_000) + `x]}`
	for _, tc := range []struct {
		name, body, contentType string
		rules                   bodyRules
		status                  int
		says                    []string
		details                 bodyDetails
	}{
		{"vacío", "", "", strict, 400, []string{"vacío", "tag, tx, files, files[].path"}, bodyDetails{}},
		{"cortado", `{"tag":"v1"`, "", strict, 400, []string{"incompleto"}, bodyDetails{}},
		{"sintaxis", "{\n  \"tag\": ,\n}", "", strict, 400, []string{"línea 2, columna 10"}, bodyDetails{Line: 2, Column: 10}},
		{"sintaxis lejos", long, "", strict, 400, []string{"línea 30001, columna 1"}, bodyDetails{Line: 30001, Column: 1}},
		{"formulario", "tag=v1", "application/x-www-form-urlencoded", strict, 400, []string{"Content-Type: application/json"}, bodyDetails{Line: 1, Column: 2}},
		{"campo ajeno", `{"tag":"v1","zzz":1}`, "", strict, 400, []string{"«zzz»", "Admite: tag, tx, files, files[].path."},
			bodyDetails{Field: "zzz", Expected: "tag, tx, files, files[].path"}},
		{"tipo", `{"tx":"secreto-123"}`, "", strict, 400, []string{"«tx»", "un número entero desde 0", "llegó texto"},
			bodyDetails{Field: "tx", Expected: "un número entero desde 0"}},
		{"no es objeto", `[1]`, "", strict, 400, []string{"El cuerpo tiene que ser un objeto", "llegó una lista"}, bodyDetails{Expected: "un objeto"}},
		{"demasiado grande", `{"tag":"0123456789012345"}`, "", bodyRules{max: 16}, 413, []string{"16 bytes"}, bodyDetails{Limit: 16}},
		{"respuesta propia", `{"token":"secreto-123"}`, "", bodyRules{strict: true, unknown: map[string]bodyHint{"token": {"token_not_accepted", "Aquí no."}}},
			400, []string{"Aquí no."}, bodyDetails{Field: "token"}},
	} {
		good, status, code, msg, d := send(tc.body, tc.contentType, tc.rules)
		if good || status != tc.status || code == "" {
			t.Errorf("%s: aceptado=%v estado=%d código=%q", tc.name, good, status, code)
			continue
		}
		for _, want := range tc.says {
			if !strings.Contains(msg, want) {
				t.Errorf("%s: falta %q en %q", tc.name, want, msg)
			}
		}
		if strings.Contains(msg, "secreto-123") {
			t.Errorf("%s: repite un valor: %q", tc.name, msg)
		}
		if d != tc.details {
			t.Errorf("%s: details = %+v, quería %+v", tc.name, d, tc.details)
		}
	}
	// Un nombre que no parece un nombre tampoco se repite.
	key := "clave secreta " + strings.Repeat("k", 40)
	if _, _, _, msg, d := send(`{"`+key+`":1}`, "", strict); strings.Contains(msg, "secreta") || d.Field != "" {
		t.Errorf("repite la clave: %q %+v", msg, d)
	}
	if good, _, _, msg, _ := send("", "", bodyRules{max: 16, optional: true}); !good {
		t.Errorf("un cuerpo vacío opcional se rechaza: %q", msg)
	}
	if good, _, _, msg, _ := send(`{"tag":"v1","de_mas":1}`, "text/plain", bodyRules{max: 1 << 10}); !good {
		t.Errorf("una ruta que no es estricta rechaza: %q", msg)
	}
}

func TestCuerpoConNULSeRechazaDiciendoQuitarlo(t *testing.T) {
	read := func(body string, rules bodyRules) (bool, *httptest.ResponseRecorder) {
		w := httptest.NewRecorder()
		var in struct {
			Body string `json:"body"`
		}
		r := httptest.NewRequest(http.MethodPost, "/api/v1/x", iotest.OneByteReader(strings.NewReader(body)))
		return readBody(w, r, &in, rules), w
	}
	for _, body := range []string{`{"body":"x\u0000y"}`, `{"body":"\\\u0000"}`, `{"body":"\u0041\u0000"}`} {
		got, w := read(body, bodyRules{max: 1 << 10})
		if got || w.Code != http.StatusUnprocessableEntity || !strings.Contains(w.Body.String(), "carácter nulo") {
			t.Fatalf("%s: leído=%v código %d %s", body, got, w.Code, w.Body)
		}
	}
	// Una barra escapada seguida de «u0000» es texto corriente.
	for _, body := range []string{`{"body":"x\\u0000y"}`, `{"body":"a\u000Ab 0000"}`} {
		if got, w := read(body, bodyRules{max: 1 << 10}); !got {
			t.Fatalf("%s: rechazado: %d %s", body, w.Code, w.Body)
		}
	}
}
