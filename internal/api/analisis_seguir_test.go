package api_test

import (
	"strings"
	"testing"

	"jighub/internal/authz"
)

// Los avisos de cambios solo llegan a quien los pide y puede ver: la cobertura que baja, agrupada.
func TestAnalisisAvisaSiEmpeora(t *testing.T) {
	f := setup(t)
	f.withGate(t)
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks, authz.ProjectLand, authz.ProjectSettings)
	const full = "SF:a/b.go\nDA:1,1\nDA:2,1\nend_of_record\n"
	const half = "SF:a/b.go\nDA:1,1\nDA:2,0\nend_of_record\n"
	upload := func(tx, body string) {
		t.Helper()
		if code, obj, _ := f.send("POST", gateBase+"/changes/"+tx+"/analysis/coverage?format=lcov", admin, body); code != 201 {
			t.Fatalf("cobertura @%s: %d %v", tx, code, obj)
		}
	}
	if code, obj, _ := f.send("PUT", gateBase+"/analysis/follow", admin, `{"follow":true}`); code != 200 || obj["follow"] != true {
		t.Fatalf("pedir avisos: %d %v", code, obj)
	}
	upload("1", full) // sin anterior no hay con qué comparar
	if n, text := f.notices(t, f.ana); n != 0 {
		t.Fatalf("primer informe: %d %s", n, text)
	}
	upload("2", half)
	n, text := f.notices(t, f.ana)
	if n != 1 || !strings.Contains(text, "50,0 %") || !strings.Contains(text, "100,0 %") || strings.Contains(text, "a/b.go") {
		t.Fatalf("baja: %d %s", n, text)
	}
	upload("3", full)
	upload("4", half) // en la misma hora se junta con el anterior
	if n, _ := f.notices(t, f.ana); n != 1 {
		t.Fatalf("agrupado: %d", n)
	}
	if n, text := f.notices(t, f.beto); n != 0 {
		t.Fatalf("quien no los pidió: %d %s", n, text)
	}
}

// «at» con «tx», «range» o sin «path» no se admite.
func TestAnalisisEnUnCambioPideRuta(t *testing.T) {
	f := setup(t)
	f.withGate(t)
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	for _, q := range []string{"?at=2", "?at=x&path=a.go", "?at=2&path=a.go&tx=1", "?at=2&path=a.go&range=@1..@2"} {
		if code, _, _ := f.send("GET", gateBase+"/analysis/findings"+q, admin, ""); code != 400 {
			t.Errorf("%s: %d", q, code)
		}
	}
}

// «new» marca lo que el informe anterior de la herramienta no traía.
func TestAnalisisMarcaLoNuevoDelUltimoInforme(t *testing.T) {
	f := setup(t)
	f.withGate(t)
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectChecks, authz.ProjectLand)
	for _, up := range []struct{ tx, body string }{{"1", sarifOne}, {"2", sarifOne}} {
		if code, obj, _ := f.send("POST", gateBase+"/changes/"+up.tx+"/analysis/sarif", admin, up.body); code != 201 {
			t.Fatalf("@%s: %d %v", up.tx, code, obj)
		}
	}
	_, _, found := f.send("GET", gateBase+"/analysis/findings", admin, "")
	if len(found) == 0 || found[0].(map[string]any)["new"] != false {
		t.Fatalf("el mismo que antes no es nuevo: %v", found)
	}
}

// «changed=true» es de un cambio concreto: sin `tx`, o con `range`, no se admite.
func TestAnalisisDeLoCambiadoPideUnCambio(t *testing.T) {
	f := setup(t)
	f.withGate(t)
	admin := f.token(t, f.ana, f.ana, authz.ProjectRead, authz.ProjectLand)
	for _, q := range []string{"?changed=true", "?changed=true&range=@1..@2", "?changed=true&tx=2&range=@1..@2"} {
		if code, _, _ := f.send("GET", gateBase+"/analysis/coverage"+q, admin, ""); code != 400 {
			t.Errorf("%s: %d", q, code)
		}
	}
}
