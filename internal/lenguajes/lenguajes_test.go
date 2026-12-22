package lenguajes

import (
	"math"
	"testing"
)

func TestClasificar(t *testing.T) {
	casos := []struct {
		ruta   string
		tam    int64
		lang   string
		cuenta bool
	}{
		{"main.go", 100, "Go", true},
		{"cmd/app/main.go", 100, "Go", true},
		{"web/src/app.ts", 10, "TypeScript", true},
		{"a.templ", 10, "Templ", true},
		{"Makefile", 10, "Makefile", true},
		{"Dockerfile", 10, "Dockerfile", true},
		{"scripts/run.sh", 10, "Shell", true},
		{"data/rareza.xyzzy", 10, Otros, true}, // extensión que nadie conoce
		// excluidos
		{"vendor/x/y.go", 100, "", false},
		{"web/node_modules/a/b.js", 100, "", false},
		{"internal/web/static/dist/app-1.js", 100, "", false},
		{"dist/x.css", 1, "", false},
		{"internal/web/views_templ.go", 100, "", false},
		{"internal/store/q.sql.go", 100, "", false},
		{"api/x.pb.go", 100, "", false},
		{"static/app.min.js", 100, "", false},
		{"package-lock.json", 100, "", false},
		{"web/yarn.lock", 100, "", false},
		{"go.sum", 100, "", false},
		{"Cargo.lock", 100, "", false},
		{"logo.png", 100, "", false},
		{"fuentes/a.woff2", 100, "", false},
		{"build/app.zip", 100, "", false},
		{"README.md", 100, "", false},
		{"datos/eventos.jsonl", 100, "", false},
		{"config.json", 100, "", false},
		{"ci.yml", 100, "", false},
		{"datos/ventas.csv", 100, "", false},
		{"Cargo.toml", 100, "", false},
		{"go.mod", 10, "", false},
		{".gitignore", 10, "", false},
		{".env", 10, "", false},
		{"notas.txt", 100, "", false},
		{"LICENSE", 100, "", false},
		{"LICENSE.md", 100, "", false},
		{"README", 100, "", false},
		{".prettierrc", 100, "", false},
		{"vacio.go", 0, "", false},
	}
	for _, c := range casos {
		l, ok := Clasificar(c.ruta, c.tam)
		if l != c.lang || ok != c.cuenta {
			t.Errorf("Clasificar(%q) = %q, %v; quería %q, %v", c.ruta, l, ok, c.lang, c.cuenta)
		}
	}
	// vendor solo cuenta como carpeta, no como parte de un nombre
	if l, ok := Clasificar("vendors/a.go", 1); !ok || l != "Go" {
		t.Errorf("vendors/ no es vendor/: %q %v", l, ok)
	}
	if !CarpetaExcluida("vendor") || CarpetaExcluida("src") {
		t.Error("CarpetaExcluida")
	}
}

func TestPartes(t *testing.T) {
	var d Desglose
	d.Sumar("Go", 6000)
	d.Sumar("Go", 2000)
	d.Sumar("Templ", 1500)
	d.Sumar("CSS", 300)
	d.Sumar(Otros, 150)
	d.Sumar("Shell", 50)
	ps := Partes(d, 7)
	if len(ps) != 5 || ps[0].Nombre != "Go" || ps[0].Archivos != 2 || ps[len(ps)-1].Nombre != Otros {
		t.Fatalf("partes: %+v", ps)
	}
	var suma float64
	for _, p := range ps {
		suma += p.Porcentaje
	}
	if math.Abs(suma-100) > 1e-9 || math.Abs(ps[0].Porcentaje-80) > 1e-9 {
		t.Errorf("porcentajes: %+v (suma %v)", ps, suma)
	}
	// con tope de 3: Go, Templ y «Otros» (lo demás, sumado a lo que ya era Otros)
	ps = Partes(d, 3)
	if len(ps) != 3 || ps[1].Nombre != "Templ" || ps[2].Nombre != Otros || ps[2].Bytes != 500 || ps[2].Archivos != 3 {
		t.Errorf("con tope 3: %+v", ps)
	}
	if Partes(Desglose{}, 5) != nil {
		t.Error("sin bytes no hay partes")
	}
	var a, b Desglose
	a.Sumar("Go", 10)
	b.Sumar("Go", 5)
	b.Sumar("CSS", 1)
	a.SumarDesglose(b)
	if a.Bytes["Go"] != 15 || a.Archivos["Go"] != 2 || a.Bytes["CSS"] != 1 || a.Total() != 16 {
		t.Errorf("SumarDesglose: %+v", a)
	}
	var vacio Desglose
	vacio.SumarDesglose(b)
	if vacio.Total() != 6 {
		t.Errorf("SumarDesglose sobre vacío: %+v", vacio)
	}
}
