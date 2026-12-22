package proposals

import (
	"context"
	"testing"
)

func TestReplaceLine(t *testing.T) {
	sg := func(line int, original string, lines ...string) Suggestion {
		return Suggestion{Path: "f", Line: line, Original: original, Lines: lines}
	}
	old := "a\nb\nc\n}\nx\n}\n"
	for name, c := range map[string]struct {
		cur, want string // want vacío: se rechaza
		sg        Suggestion
	}{
		"igual":                    {old, "a\nB\nB2\nc\n}\nx\n}\n", sg(2, "b", "B", "B2")},
		"se movió":                 {"z\nz2\n" + old, "z\nz2\na\nB\nc\n}\nx\n}\n", sg(2, "b", "B")},
		"cambiaron las vecinas":    {"A\nb\nC\n}\nx\n}\n", "A\nB\nC\n}\nx\n}\n", sg(2, "b", "B")},
		"borra la línea":           {old, "a\nc\n}\nx\n}\n", sg(2, "b")},
		"repetida, intacta":        {old, "a\nb\nc\nfin\nx\n}\n", sg(4, "}", "fin")},
		"cambió la línea":          {"a\nbb\nc\n}\nx\n}\n", "", sg(2, "b", "B")},
		"se borró la línea":        {"a\nc\n}\nx\n}\n", "", sg(2, "b", "B")},
		"solo queda la otra igual": {"a\nb\nc\ny\nz\n}\n", "", sg(4, "}", "fin")},
		"contexto que no coincide": {old, "", sg(2, "otra", "B")},
		"sin cambio":               {old, "", sg(2, "b", "b")},
		"fuera del archivo":        {old, "", sg(40, "b", "B")},
	} {
		got, err := replaceLine(context.Background(), []byte(old), []byte(c.cur), c.sg)
		if c.want == "" {
			if err == nil || !IsUserError(err) {
				t.Errorf("%s: debía negarse, salió %q %v", name, got, err)
			}
		} else if err != nil || string(got) != c.want {
			t.Errorf("%s: %q %v, quería %q", name, got, err, c.want)
		}
	}

	// Sobre un rango se sustituye el rango entero, y solo si sigue igual y seguido.
	rg := func(start, line int, original string, lines ...string) Suggestion {
		s := sg(line, original, lines...)
		s.Start = start
		return s
	}
	for name, c := range map[string]struct {
		cur, want string // want vacío: se rechaza
		sg        Suggestion
	}{
		"rango igual":          {old, "a\nX\n}\nx\n}\n", rg(2, 3, "b\nc", "X")},
		"rango que se movió":   {"z\n" + old, "z\na\nX\nY\nZ\n}\nx\n}\n", rg(2, 3, "b\nc", "X", "Y", "Z")},
		"borra el rango":       {old, "a\n}\nx\n}\n", rg(2, 3, "b\nc")},
		"cambió una del rango": {"a\nb\nC\n}\nx\n}\n", "", rg(2, 3, "b\nc", "X")},
		"metieron en medio":    {"a\nb\nnueva\nc\n}\nx\n}\n", "", rg(2, 3, "b\nc", "X")},
		"faltan líneas":        {old, "", rg(2, 3, "b", "X")},
		"rango fuera":          {old, "", rg(6, 9, "}\n\n\n", "X")},
		"rango sin cambio":     {old, "", rg(2, 3, "b\nc", "b", "c")},
	} {
		got, err := replaceLine(context.Background(), []byte(old), []byte(c.cur), c.sg)
		if c.want == "" {
			if err == nil || !IsUserError(err) {
				t.Errorf("%s: debía negarse, salió %q %v", name, got, err)
			}
		} else if err != nil || string(got) != c.want {
			t.Errorf("%s: %q %v, quería %q", name, got, err, c.want)
		}
	}

	// Los saltos de línea se conservan: CRLF, y la última línea sin salto.
	got, err := replaceLine(context.Background(), []byte("a\r\nb\r\nc"), []byte("a\r\nb\r\nc"), sg(2, "b", "B\r", "B2"))
	if err != nil || string(got) != "a\r\nB\r\nB2\r\nc" {
		t.Errorf("CRLF: %q %v", got, err)
	}
	if got, err = replaceLine(context.Background(), []byte("a\r\nb"), []byte("a\r\nb"), sg(2, "b", "B", "C")); err != nil || string(got) != "a\r\nB\r\nC" {
		t.Errorf("sin salto final: %q %v", got, err)
	}
}
