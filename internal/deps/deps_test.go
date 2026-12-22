package deps

import (
	"fmt"
	"slices"
	"testing"

	"jighub/internal/deps/lockfile"
	"jighub/internal/deps/osv"
)

// Un «no» solo se afirma si el formato lo declara; un «sí», siempre.
func TestLoQueUnFormatoNoDiceNoSeAfirma(t *testing.T) {
	if known(false, false) != nil {
		t.Error("un «no» sin declarar se afirmó")
	}
	if v := known(true, false); !Yes(v) {
		t.Error("un «sí» se perdió")
	}
	if v := known(false, true); !No(v) {
		t.Error("un «no» declarado se perdió")
	}
	for path, want := range map[string][2]bool{
		"go.mod":                {true, false},
		"api/composer.lock":     {false, true},
		"poetry.lock":           {false, false},
		"app/gradle.lockfile":   {false, true},
		"web/package-lock.json": {false, true}, // versión 1
	} {
		if direct, dev := says(path, []byte(`{"lockfileVersion":1}`)); direct != want[0] || dev != want[1] {
			t.Errorf("%s: directo %v, desarrollo %v", path, direct, dev)
		}
	}
}

func TestCadenaDesdeUnaDirecta(t *testing.T) {
	yes, no := true, false
	pkgs := []Package{
		{Name: "a", Version: "1", Path: "p", Direct: &yes},
		{Name: "b", Version: "1", Path: "p", Direct: &no, UsedBy: []string{"a@1", "c@1"}},
		{Name: "c", Version: "1", Path: "p", Direct: &no, UsedBy: []string{"b@1"}}, // ciclo con b
		{Name: "d", Version: "1", Path: "p", Direct: &no},
	}
	chains := NewChains(pkgs)
	if got := chains.To("p", "c@1"); !slices.Equal(got, []string{"a@1", "b@1", "c@1"}) {
		t.Errorf("cadena: %v", got)
	}
	if got := chains.To("p", "d@1"); got != nil {
		t.Errorf("sin camino: %v", got)
	}
	if got := chains.To("otro", "c@1"); got != nil {
		t.Errorf("otro archivo: %v", got)
	}
}

// Un solo índice por archivo para todos los avisos, y la cadena no pasa de maxChain paquetes.
func TestLaCadenaTieneTope(t *testing.T) {
	yes := true
	pkgs := []Package{{Name: "p0", Version: "1", Path: "p", Direct: &yes}}
	for i := 1; i <= 2*maxChain; i++ {
		pkgs = append(pkgs, Package{Name: fmt.Sprint("p", i), Version: "1", Path: "p", UsedBy: []string{fmt.Sprint("p", i-1, "@1")}})
	}
	chains := NewChains(pkgs)
	if got := chains.To("p", fmt.Sprint("p", maxChain-1, "@1")); len(got) != maxChain || got[0] != "p0@1" {
		t.Errorf("en el tope: %d %v", len(got), got)
	}
	if got := chains.To("p", fmt.Sprint("p", maxChain, "@1")); got != nil {
		t.Errorf("pasado el tope: %d", len(got))
	}
}

// Las relaciones de un proyecto tienen presupuesto: lo que sobra no se guarda y el archivo queda recortado.
func TestLasRelacionesTienenPresupuesto(t *testing.T) {
	f := lockfile.File{Ecosystem: "npm"}
	for i := range 10 {
		f.Packages = append(f.Packages, lockfile.Package{Name: fmt.Sprint("p", i), Version: "1", Requires: []string{"a@1", "b@1", "c@1"}})
	}
	out, edges, truncated := rows(f, 1, nil, MaxPackages, 7)
	got := 0
	for _, r := range out {
		got += len(r.Requires)
	}
	if !truncated || len(out) != 10 || edges != 7 || got != 7 {
		t.Errorf("recortado %v, %d paquetes, %d relaciones (%d guardadas)", truncated, len(out), edges, got)
	}
	if _, edges, truncated := rows(f, 1, nil, MaxPackages, MaxEdges); truncated || edges != 30 {
		t.Errorf("con sitio: recortado %v, %d relaciones", truncated, edges)
	}
}

func TestLosAliasSonUnSoloFallo(t *testing.T) {
	vulns := []osv.Vuln{
		{ID: "GHSA-a", Aliases: []string{"CVE-1"}, Severity: "medium"},
		{ID: "GO-1", Aliases: []string{"CVE-1"}, Severity: "high", FixedIn: "2.0.0"},
	}
	out := distinct(vulns, func(string) bool { return false })
	if len(out) != 1 || out[0].ID != "GO-1" || out[0].Severity != "high" || out[0].FixedIn != "2.0.0" {
		t.Errorf("sin aviso previo gana el más grave: %+v", out)
	}
	// El que ya tenía aviso conserva su id, para no perder un descarte.
	out = distinct(vulns, func(id string) bool { return id == "GHSA-a" })
	if len(out) != 1 || out[0].ID != "GHSA-a" || out[0].Severity != "high" {
		t.Errorf("con aviso previo: %+v", out)
	}
}

// «Subir a» es la versión que cubre todos los abiertos del paquete, ordenada como versión y no como texto.
func TestSubirALaMayorDeLosAbiertos(t *testing.T) {
	al := func(name, fixed string) Alert {
		return Alert{Ecosystem: osv.Go, Name: name, Version: "1.0.0", FixedIn: fixed}
	}
	gone := al("yaml", "9.0.0")
	gone.Dismissed = &Dismissal{}
	list := []Alert{al("yaml", "2.2.9"), al("yaml", "2.2.10"), al("yaml", "2.2.3"), gone, al("otro", "1.1.0"), al("otro", "")}
	setUpgrades(list)
	for i, want := range []struct {
		to  string
		all bool
	}{{"2.2.10", true}, {"2.2.10", true}, {"2.2.10", true}, {"", false}, {"1.1.0", false}, {"1.1.0", false}} {
		if list[i].UpgradeTo != want.to || list[i].ClosesAll != want.all {
			t.Errorf("aviso %d: subir a %q (todos %v), se esperaba %q (%v)", i, list[i].UpgradeTo, list[i].ClosesAll, want.to, want.all)
		}
	}
}
