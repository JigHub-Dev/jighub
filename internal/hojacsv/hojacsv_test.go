package hojacsv

import "testing"

func TestCeldaNoEsFormula(t *testing.T) {
	for in, want := range map[string]string{
		"=1+1": "'=1+1", "+a": "'+a", "-a": "'-a", "@ana": "'@ana", "\t=x": "'=x", "\r@x": "'@x",
		"\u200b=x": "'=x", "a\nb": "a b", "ana": "ana", "": "",
	} {
		if got := Celda(in); got != want {
			t.Errorf("Celda(%q) = %q, se quería %q", in, got, want)
		}
	}
}
