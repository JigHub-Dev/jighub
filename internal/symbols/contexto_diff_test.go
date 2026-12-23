package symbols

import (
	"strings"
	"testing"
)

func TestEnclosing(t *testing.T) {
	src := "package x\n\nconst tope = 1\n\nfunc Uno(a int) int {\n\tb := a\n\treturn b\n}\n\nfunc Dos() {\n\t_ = tope\n}\n"
	in := Enclosing(Go, []byte(src))
	if got := in(6, 7); !strings.HasPrefix(got, "func Uno(a int) int") {
		t.Errorf("dentro de Uno: %q", got)
	}
	if got := in(5, 6); got != "" {
		t.Errorf("la firma ya se ve en el tramo: %q", got)
	}
	if got := in(9, 9); got != "" {
		t.Errorf("entre dos funciones no hay ninguna: %q", got)
	}
	if got := Enclosing(Go, []byte("package x\n"))(5, 5); got != "" {
		t.Errorf("sin definiciones: %q", got)
	}
}
