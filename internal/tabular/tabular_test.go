package tabular

import (
	"strings"
	"testing"
	"time"
)

func TestDetectSeparator(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want rune
	}{
		{"coma", "a,b,c\n1,2,3\n4,5,6\n", ','},
		{"punto y coma con decimales con coma", "a;b\n1,5;2,5\n3,5;4,5\n", ';'},
		{"tabulador", "a\tb\n1\t2\n3\t4\n", '\t'},
		{"barra vertical", "a|b|c\n1|2|3\n", '|'},
		{"comas dentro de comillas", "nombre;nota\n\"Perez, Ana\";\"a,b,c\"\n\"Gil, Luis\";\"x,y\"\n", ';'},
		{"una sola columna", "uno\ndos\ntres\n", ','},
		{"con BOM", "\xef\xbb\xbfa;b\n1;2\n", ';'},
	}
	for _, c := range cases {
		if got := DetectSeparator([]byte(c.in)); got != c.want {
			t.Errorf("%s: separador %q, quería %q", c.name, got, c.want)
		}
	}
}

func TestParseQuotesAndNewlines(t *testing.T) {
	in := "id,texto,precio\n1,\"hola, mundo\",10.5\n2,\"dos\nlíneas\",-3\n3,\"con \"\"comillas\"\"\",1e3\n"
	tb, err := Parse([]byte(in), 0)
	if err != nil {
		t.Fatal(err)
	}
	if tb.Cols != 3 || len(tb.Rows) != 3 || tb.Sep != ',' {
		t.Fatalf("forma: cols=%d filas=%d sep=%q", tb.Cols, len(tb.Rows), tb.Sep)
	}
	if tb.Rows[0][1] != "hola, mundo" || tb.Rows[1][1] != "dos\nlíneas" || tb.Rows[2][1] != `con "comillas"` {
		t.Errorf("celdas: %q", tb.Rows)
	}
	if want := []bool{true, false, true}; tb.Numeric[0] != want[0] || tb.Numeric[1] != want[1] || tb.Numeric[2] != want[2] {
		t.Errorf("columnas numéricas: %v", tb.Numeric)
	}
}

func TestParseRaggedRowsAreHandled(t *testing.T) {
	tb, err := Parse([]byte("a,b,c\n1,2\n3,4,5,6\n"), 0)
	if err != nil {
		t.Fatal(err)
	}
	if tb.Cols != 4 {
		t.Fatalf("columnas: %d", tb.Cols)
	}
	// Las filas no se rellenan: cada una conserva las celdas que trae.
	if len(tb.Rows[0]) != 2 || len(tb.Rows[1]) != 4 {
		t.Errorf("filas: %q", tb.Rows)
	}
	if !tb.Numeric[0] || !tb.Numeric[3] {
		t.Errorf("columnas numéricas con filas cortas: %v", tb.Numeric)
	}
	if len(tb.Header) != 4 {
		t.Errorf("el encabezado también se completa: %d", len(tb.Header))
	}
}

func TestParseLenientAndErrors(t *testing.T) {
	tb, err := Parse([]byte("a,b\n1,x\"y\n"), 0) // comilla suelta dentro de un campo sin comillas
	if err != nil || !tb.Lenient || tb.Rows[0][1] != `x"y` {
		t.Errorf("comilla suelta: %v lenient=%v", err, tb != nil && tb.Lenient)
	}
	if _, err := Parse([]byte(""), 0); err == nil {
		t.Error("un archivo vacío debe dar error")
	}
	if _, err := Parse([]byte("  \n\n"), 0); err == nil {
		t.Error("un archivo en blanco debe dar error")
	}
	if _, err := Parse([]byte("a,b\x00c\n1,2\n"), 0); err != ErrFormat {
		t.Errorf("bytes nulos: %v", err)
	}
	huge := "a,b\n1,\"" + strings.Repeat("x\n", 500) + "\n"
	if _, err := Parse([]byte(huge), 0); err == nil {
		t.Error("una comilla que se traga el archivo debe dar error")
	}
}

func TestHeaderOnly(t *testing.T) {
	tb, err := Parse([]byte("a,b,c\n"), 0)
	if err != nil || len(tb.Rows) != 0 || tb.Cols != 3 {
		t.Fatalf("solo encabezado: %v %+v", err, tb)
	}
}

func TestIsNumber(t *testing.T) {
	for _, s := range []string{"1", "-2", "+3.5", "1e5", "0.25", "12%"} {
		if !IsNumber(s) {
			t.Errorf("%q es número", s)
		}
	}
	for _, s := range []string{"", "a", "1,5", "NaN", "Inf", "1-2", "--", "e", "12abc", "0x10"} {
		if IsNumber(s) {
			t.Errorf("%q no es número", s)
		}
	}
}

// Ataque: una fila anchísima seguida de muchas cortas se rellenaba hasta cientos de GB.
func TestParseAttackWide(t *testing.T) {
	for name, data := range map[string]string{
		"ancha y larga": strings.Repeat(",", 500_000) + "\n" + strings.Repeat("x\n", 250_000),
		"mil por mil":   strings.Repeat(",", 999) + "\n" + strings.Repeat("x\n", 200_000),
	} {
		start := time.Now()
		if _, err := Parse([]byte(data), ','); err == nil {
			t.Fatalf("%s: debía rechazarla", name)
		}
		if d := time.Since(start); d > time.Second {
			t.Fatalf("%s: tardó %s", name, d)
		}
	}
}
