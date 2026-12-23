package tapado

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"jighub/internal/store"
)

// deMentira cambia el detector por uno que tapa «SECRETO» mientras dura la prueba.
func deMentira(t *testing.T) {
	antes, habia := detector, puesto
	Registrar(func(s string) string { return strings.ReplaceAll(s, "SECRETO", "[clave tapada: x]") })
	t.Cleanup(func() { detector, puesto = antes, habia })
}

func TestCamposSoloLosNombrados(t *testing.T) {
	deMentira(t)
	type rec struct {
		Motive  string  `json:"motive"`
		Last    *string `json:"last_motive"`
		Path    string  `json:"path"`
		Records []struct{ Task string }
		Raw     json.RawMessage `json:"data"`
		Free    any             `json:"free"`
	}
	s := "SECRETO"
	v := rec{Motive: "a SECRETO", Last: &s, Path: "SECRETO", Records: []struct{ Task string }{{"SECRETO"}},
		Raw: json.RawMessage(`{"motive":"SECRETO","path":"SECRETO","n":12345678901234567}`), Free: map[string]any{"task": "SECRETO"}}
	Campos(&v, func() bool { return false }, "motive", "lastmotive", "task")
	if v.Motive != "a SECRETO" {
		t.Fatal("sin permiso de escribir no se toca nada")
	}
	Campos(&v, nil, "motive", "lastmotive", "task")
	out, _ := json.Marshal(v)
	if strings.Count(string(out), "SECRETO") != 2 || v.Path != "SECRETO" || !strings.Contains(string(v.Raw), "12345678901234567") {
		t.Fatalf("%s", out)
	}
}

func TestJSONSinNadaQueTaparNoCambia(t *testing.T) {
	deMentira(t)
	raw := []byte(`{"b":1, "a":"x"}`)
	if got := JSON(raw); string(got) != string(raw) {
		t.Fatalf("cambió: %s", got)
	}
	if got := JSON([]byte(`{"data":{"motive":"SECRETO","lista":["SECRETO"]}}`)); strings.Contains(string(got), "SECRETO") {
		t.Fatalf("quedó: %s", got)
	}
}

// Lo guardado se tapa solo a quien no es miembro, fila por fila.
func TestPorMiembro(t *testing.T) {
	deMentira(t)
	mio, ajeno := uuid.New(), uuid.New()
	ctx := ConFuera(context.Background(), func(_ context.Context, p uuid.UUID) bool { return p == ajeno })
	filas := func() []store.TrunkIndex {
		return []store.TrunkIndex{{ProjectID: mio, Motive: "SECRETO"}, {ProjectID: ajeno, Motive: "SECRETO", Task: "SECRETO"}}
	}
	v := filas()
	porMiembro(ctx, uuid.Nil, &v, "motive", "task")
	if v[0].Motive != "SECRETO" || strings.Contains(v[1].Motive+v[1].Task, "SECRETO") {
		t.Fatalf("%q %q %q", v[0].Motive, v[1].Motive, v[1].Task)
	}
	v = filas()
	porMiembro(ComoSistema(ctx), uuid.Nil, &v, "motive", "task")
	if v[1].Motive != "SECRETO" {
		t.Fatal("lo que se calcula para guardar no se tapa")
	}
}
