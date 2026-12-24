package espera

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func leido[T any](t *testing.T, s string) T {
	t.Helper()
	var x T
	if err := json.Unmarshal([]byte(s), &x); err != nil {
		t.Fatal(err)
	}
	return x
}

func revisa(t *testing.T, r Resultado, hecho, imposible, falta string) {
	t.Helper()
	for _, c := range [][2]string{{r.Hecho, hecho}, {r.Imposible, imposible}, {r.Falta, falta}} {
		if c[1] == "" && c[0] != "" || !strings.Contains(c[0], c[1]) {
			t.Errorf("%+v: quería %q, %q, %q", r, hecho, imposible, falta)
			return
		}
	}
}

func TestVerde(t *testing.T) {
	rojo := leido[Verificacion](t, `{"enabled":true,"status":"red","green":{"tx":3},"incident":{"suspects":[5],"tests":["TestX"]},"reverts":[{"tx":4,"revert_tx":6,"summary":"rompia"}]}`)
	revisa(t, Verde(rojo, 0, false), "", "", "vuelva a verde")
	revisa(t, Verde(rojo, 5, false), "", "", "sospechosos")
	revisa(t, Verde(rojo, 3, false), "dio por bueno @3", "", "")
	revisa(t, Verde(rojo, 3, true), "", "", "llegue a @3")
	revisa(t, Verde(rojo, 4, false), "", "@4 se revirtió en @6", "")
	bien := leido[Verificacion](t, `{"enabled":true,"status":"unverified","green":{"tx":9}}`)
	revisa(t, Verde(bien, 0, false), "no está en rojo (verde hasta @9)", "", "")
	revisa(t, Verde(leido[Verificacion](t, `{"enabled":false,"status":"unverified"}`), 0, false), "", "no tiene verificador", "")
	for reason, dice := range map[string]string{"no_runner": "no hay ningún runner", "no_matching_runner": "ningún runner conectado sirve"} {
		solo := leido[Verificacion](t, `{"enabled":true,"status":"unverified","untested":{"reason":"`+reason+`"}}`)
		revisa(t, Verde(solo, 3, false), "", "", dice)
	}
}

func TestRetenido(t *testing.T) {
	lista := leido[[]Retencion](t, `[{"id":"A1","state":"pending"},{"id":"A2","state":"landed","tx":7},
		{"id":"A3","state":"rejected","decision":{"reason":"no así"}},{"id":"A4","state":"approved"},{"id":"A5","state":"blocked"}]`)
	revisa(t, Retenido(lista, "A1"), "", "", "apruebe o lo rechace")
	revisa(t, Retenido(lista, "A2"), "entró como @7", "", "")
	revisa(t, Retenido(lista, "A3"), "", "rechazaron", "")
	if r := Retenido(lista, "A3"); r.Ajeno != "no así" {
		t.Errorf("el motivo va aparte: %+v", r)
	}
	revisa(t, Retenido(lista, "A4"), "", "", "que entre")
	revisa(t, Retenido(lista, "A5"), "", "no pudo entrar", "")
	revisa(t, Retenido(lista, "A9"), "", "no hay un cambio retenido", "")
}

func TestColaSigueConSuCursor(t *testing.T) {
	cola := leido[[]EnCola](t, `[{"number":3},{"number":4,"agent":"bot"},{"number":5,"waiting":"bloqueado"}]`)
	r, libres, err := Cola("", cola)
	if err != nil || len(libres) != 1 || libres[0].Number != 3 || r.Cursor != "q:3" || r.Hecho == "" {
		t.Fatalf("la primera: %+v %v %v", r, libres, err)
	}
	// Lo ya dicho no vuelve a contar.
	if r, _, _ = Cola("q:3", cola); r.Falta == "" || r.Cursor != "q:3" {
		t.Errorf("sin nada nuevo: %+v", r)
	}
	// Lo que dejó de estar libre se olvida y cuenta otra vez al volver.
	if r, _, _ = Cola("q:3", nil); r.Cursor != "q:" {
		t.Errorf("se fue: %+v", r)
	}
	if r, _, _ = Cola("q:", cola); r.Hecho == "" {
		t.Errorf("volvió: %+v", r)
	}
	for _, malo := range []string{"3", "t:3", "q:x", "q:-1", "q:3."} {
		if _, _, err := Cola(malo, cola); !errors.Is(err, ErrCursor) {
			t.Errorf("%q: %v", malo, err)
		}
	}
}

func TestAvance(t *testing.T) {
	plan := func(s string) Plan { return leido[Plan](t, s) }
	uno := plan(`{"number":1,"total":3,"in_progress":1,"pending":2,"tasks":[{"number":2,"state":"in_progress"},{"number":3,"state":"pending"},{"number":4,"state":"pending"}]}`)
	r, err := Avance("", uno)
	if err != nil || r.Falta == "" || r.Cursor != "t:" {
		t.Fatalf("al empezar: %+v %v", r, err)
	}
	dos := plan(`{"number":1,"total":3,"done":1,"failed":1,"pending":1,"tasks":[{"number":2,"state":"done"},{"number":3,"state":"failed"},{"number":4,"state":"pending"}]}`)
	r, _ = Avance("t:", dos)
	revisa(t, r, "#2 hecha, #3 fallada", "", "")
	if r.Cursor != "t:2h.3f" {
		t.Errorf("cursor: %q", r.Cursor)
	}
	// Sin cursor, lo que ya estaba no es novedad.
	r, _ = Avance("", dos)
	revisa(t, r, "", "", "alguna tarea")
	atascado := plan(`{"number":1,"total":2,"done":1,"failed":1,"tasks":[{"number":2,"state":"done"},{"number":3,"state":"failed"}]}`)
	r, _ = Avance("t:2h.3f", atascado)
	revisa(t, r, "", "no avanzará solo", "")
	r, _ = Avance("", plan(`{"number":1,"total":2,"done":1,"discarded":1}`))
	revisa(t, r, "terminado", "", "")
	r, _ = Avance("", plan(`{"number":1}`))
	revisa(t, r, "", "no tiene sub-tareas", "")
	if _, err := Avance("q:3", uno); !errors.Is(err, ErrCursor) {
		t.Errorf("un cursor de la cola: %v", err)
	}
}
