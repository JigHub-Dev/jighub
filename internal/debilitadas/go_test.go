package debilitadas

import (
	"fmt"
	"strings"
	"testing"
)

// halla resume los avisos de un cambio como «clase nombre», con las cuentas si las hay.
func halla(archivos ...Archivo) string {
	var out []string
	for _, a := range Analizar(archivos).Avisos {
		s := a.Clase + " " + a.Prueba
		if a.Antes+a.Despues > 0 {
			s += fmt.Sprintf(" %d>%d", a.Antes, a.Despues)
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}

// cambia es un archivo editado; antes o después vacíos son un archivo que no existía o ya no existe.
func cambia(path, antes, despues string) Archivo {
	a := Archivo{Path: path}
	if antes != "" {
		a.Old = []byte(antes)
	}
	if despues != "" {
		a.New = []byte(despues)
	}
	return a
}

const goAntes = `package x

import "testing"

func TestSuma(t *testing.T) {
	got := Suma(2, 2)
	if got != 4 {
		t.Errorf("Suma = %d, quiero 4 } // no es código", got)
	}
	if Suma(0, 0) != 0 {
		t.Error("cero")
	}
}

func TestResta(t *testing.T) {
	for _, c := range []struct{ a, b, w int }{
		{3, 1, 2},
		{1, 1, 0},
		{5, 2, 3},
	} {
		if got := Resta(c.a, c.b); got != c.w {
			t.Errorf("Resta(%d, %d) = %d", c.a, c.b, got)
		}
	}
}
`

func TestGoSinCambios(t *testing.T) {
	if got := halla(cambia("x_test.go", goAntes, goAntes)); got != "" {
		t.Fatalf("sin tocar nada avisa: %s", got)
	}
}

func TestGoDebilitadas(t *testing.T) {
	rep := func(old, new string) string { return strings.Replace(goAntes, old, new, 1) }
	resta := goAntes[strings.Index(goAntes, "func TestResta"):]
	for name, c := range map[string]struct{ despues, quiero string }{
		"borrada":               {strings.Replace(goAntes, resta, "", 1), "borrada TestResta"},
		"comentada":             {strings.Replace(goAntes, resta, "/*"+resta+"*/", 1), "borrada TestResta"},
		"saltada":               {rep("got := Suma(2, 2)", "t.Skip(\"luego\")\n\tgot := Suma(2, 2)"), "saltada TestSuma"},
		"return al entrar":      {rep("got := Suma(2, 2)", "return\n\tgot := Suma(2, 2)"), "saltada TestSuma"},
		"salto con condición":   {rep("got := Suma(2, 2)", "if testing.Short() {\n\t\tt.Skip(\"corto\")\n\t}\n\tgot := Suma(2, 2)"), ""},
		"menos":                 {rep("t.Error(\"cero\")", "_ = 0"), "menos TestSuma 2>1"},
		"menos casos":           {rep("\t\t{5, 2, 3},\n", ""), "casos TestResta 3>2"},
		"más casos":             {rep("\t\t{5, 2, 3},\n", "\t\t{5, 2, 3},\n\t\t{9, 9, 0},\n"), ""},
		"renombrada":            {rep("func TestSuma(", "func TestSumaEnteros("), ""},
		"renombrada y retocada": {strings.Replace(rep("func TestSuma(", "func TestAdicion("), "Suma(0, 0) != 0", "Suma(0, 0) != 1", 1), ""},
		"sacada a una función": {rep("if Suma(0, 0) != 0 {\n\t\tt.Error(\"cero\")\n\t}", "compara(t, Suma(0, 0), 0)") +
			"\nfunc compara(t *testing.T, a, b int) {\n\tif a != b {\n\t\tt.Error(a, b)\n\t}\n}\n", ""},
		"partida en dos": {rep("if Suma(0, 0) != 0 {\n\t\tt.Error(\"cero\")\n\t}\n}", "}\n\nfunc TestSumaCero(t *testing.T) {\n\tif Suma(0, 0) != 0 {\n\t\tt.Error(\"cero\")\n\t}\n}"), ""},
	} {
		if got := halla(cambia("x_test.go", goAntes, c.despues)); got != c.quiero {
			t.Errorf("%s: %q, quiero %q", name, got, c.quiero)
		}
	}
}

func TestGoMovidaABorradaYConSuCodigo(t *testing.T) {
	resta := goAntes[strings.Index(goAntes, "func TestResta"):]
	sin := strings.Replace(goAntes, resta, "", 1)
	movida := "package x\n\nimport \"testing\"\n\n" + resta
	if got := halla(cambia("x_test.go", goAntes, sin), cambia("resta_test.go", "", movida)); got != "" {
		t.Errorf("movida a otro archivo: %s", got)
	}
	ren := Archivo{Path: "y_test.go", OldPath: "x_test.go", Old: []byte(goAntes), New: []byte(goAntes)}
	if got := halla(ren); got != "" {
		t.Errorf("archivo renombrado: %s", got)
	}
	if got := halla(cambia("x_test.go", goAntes, "")); got != "borrada TestSuma; borrada TestResta" {
		t.Errorf("borrar solo el archivo de pruebas: %q", got)
	}
	if got := halla(cambia("x_test.go", goAntes, ""), cambia("x.go", "package x\n", "")); got != "" {
		t.Errorf("borrar el código con sus pruebas: %q", got)
	}
}

// Sacar la tabla de casos fuera de la prueba no es probar menos.
func TestGoTablaSacadaFuera(t *testing.T) {
	ini, fin := strings.Index(goAntes, "[]struct{ a, b, w int }{"), strings.Index(goAntes, "} {\n\t\tif got := Resta")
	despues := goAntes[:ini] + "casosDeResta" + goAntes[fin+1:] +
		"\nvar casosDeResta = []struct{ a, b, w int }{{3, 1, 2}, {1, 1, 0}, {5, 2, 3}}\n"
	if got := halla(cambia("x_test.go", goAntes, despues)); got != "" {
		t.Errorf("tabla fuera: %q", got)
	}
}

// Casos de la historia real que no son debilitar.
func TestGoNoSonDebilitar(t *testing.T) {
	const antes = `package x

func TestCuota(t *testing.T) {
	for _, slug := range []string{"dos", "tres"} {
		if err := crear(slug); err != nil {
			t.Fatal(slug, err)
		}
	}
	quiere(t, crear("cuatro"))
}

func TestAvisaUnaVezDeQueElTokenVence(t *testing.T) {
	s := servidor(t)
	uno := s.pide()
	dos := s.pide()
	if uno == "" || dos != "" {
		t.Error(uno, dos)
	}
}
`
	despues := strings.Replace(antes, `_, slug := range []string{"dos", "tres"} {`, "i := 2; i <= 10; i++ {\n\t\tslug := nombre(i)", 1)
	despues = strings.Replace(despues, "func TestAvisaUnaVezDeQueElTokenVence", "func TestAvisaUnaVezAlDiaDeQueElTokenVence", 1)
	despues = strings.Replace(despues, "uno := s.pide()\n\tdos := s.pide()", "reloj := nuevoReloj()\n\tuno := s.pide(reloj.hoy())\n\tdos := s.pide(reloj.hoy())", 1)
	if got := halla(cambia("x_test.go", antes, despues)); got != "" {
		t.Errorf("bucle con contador y renombrada con retoques: %q", got)
	}
	sueltas := strings.Replace(antes, "for _, slug := range []string{\"dos\", \"tres\"} {\n\t\tif err := crear(slug); err != nil {\n\t\t\tt.Fatal(slug, err)\n\t\t}\n\t}",
		"if err := crear(\"dos\"); err != nil {\n\t\tt.Fatal(err)\n\t}\n\tif err := crear(\"tres\"); err == nil {\n\t\tt.Fatal(\"entró\")\n\t}", 1)
	if got := halla(cambia("x_test.go", antes, sueltas)); got != "" {
		t.Errorf("filas escritas una a una: %q", got)
	}
}
