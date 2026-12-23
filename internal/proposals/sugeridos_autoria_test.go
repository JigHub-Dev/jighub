package proposals

import (
	"slices"
	"testing"
)

func TestBaseLines(t *testing.T) {
	// Dos tramos: en el primero se cambia una línea y una quitada empieza por «--»; en el segundo solo se añade.
	removed, around := baseLines("@@ -2,4 +2,3 @@ func f()\n a\n-b\n--- c\n+B\n d\n@@ -10 +9,2 @@\n x\n+y\n")
	if !slices.Equal(removed, []int{3, 4}) || !slices.Equal(around, []int{2, 5, 10}) {
		t.Errorf("quitadas %v, contexto %v", removed, around)
	}
	if removed, around = baseLines(""); removed != nil || around != nil {
		t.Errorf("sin diff: %v %v", removed, around)
	}
}

func TestPorQueDeUnaSugerencia(t *testing.T) {
	for _, c := range []struct {
		in   SuggestedAuthor
		want string
	}{
		{SuggestedAuthor{Percent: 40, Path: "a.go", Files: 1, Of: AuthorChanged}, "escribió el 40 % de lo que se cambia en a.go"},
		{SuggestedAuthor{Percent: 7, Path: "a.go", Files: 2, Of: AuthorWhole}, "escribió el 7 % de a.go (y líneas en otro archivo)"},
		{SuggestedAuthor{Percent: 100, Path: "a.go", Files: 4, Of: AuthorAround, Via: "bot"},
			"responde por bot, que escribió el 100 % de lo que rodea lo que se añade en a.go (y líneas en otros 3 archivos)"},
	} {
		if got := c.in.Why(); got != c.want {
			t.Errorf("%q, se esperaba %q", got, c.want)
		}
	}
}
