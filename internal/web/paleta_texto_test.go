package web

import "testing"

func TestParsePaletteQuery(t *testing.T) {
	for in, want := range map[string]paletteQuery{
		"@123":             {tx: 123},
		"#45":              {issue: 45},
		"12":               {text: "12", tx: 12, issue: 12},
		"Subasta#45":       {ProjectV: "subasta", issue: 45},
		"equipo/jig@7":     {ProjectV: "equipo/jig", tx: 7},
		"@Ana":             {text: "ana", people: true},
		"@":                {people: true},
		"#Evaluar":         {text: "evaluar", symbols: true},
		" Búsqueda ":       {text: "busqueda"},
		"src/pila.rs":      {text: "src/pila.rs"},
		"tarea:\"x\" algo": {text: "tarea:\"x\" algo"},
	} {
		if got := parsePaletteQuery(in); got != want {
			t.Errorf("%q: %+v, se esperaba %+v", in, got, want)
		}
	}
}

func TestNameScore(t *testing.T) {
	ordered := []int{
		nameScore("sub", "sub"), nameScore("sub", "subasta"), nameScore("sub", "cerrar_subasta"), nameScore("sub", "resubir"), nameScore("sbt", "subasta"),
	}
	want := []int{matchExact, matchPrefix, matchWord, matchInside, matchSubsequent}
	for i := range want {
		if ordered[i] != want[i] {
			t.Errorf("caso %d: %d, se esperaba %d", i, ordered[i], want[i])
		}
	}
	for needle, name := range map[string]string{"zz": "subasta", "bt": "subasta", "": "subasta", "a": "subasta"} {
		if sc := nameScore(needle, name); sc != 0 {
			t.Errorf("%q no debe coincidir con %q: %d", needle, name, sc)
		}
	}
	if phraseScore("avisa subasta", "Cerrar la subasta no avisa") == 0 {
		t.Error("las palabras en otro orden también cuentan")
	}
	if got := subsequencePattern("a_%"); got != `%a%\_%\%%` {
		t.Errorf("patrón sin escapar: %s", got)
	}
}
