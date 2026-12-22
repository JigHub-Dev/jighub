package md

import (
	"context"
	"testing"
)

func TestMencionCitada(t *testing.T) {
	toks, err := Tokens(context.Background(), []byte("> @ana y @luis\n> > @eva\n\n@luis\n\n> [!NOTE]\n> @zoe"))
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"ana": true, "luis": false, "eva": true, "zoe": false}
	for _, tok := range toks {
		if q, ok := want[tok.Name]; !ok || tok.Quoted != q {
			t.Errorf("%s: citada %v", tok.Name, tok.Quoted)
		}
		delete(want, tok.Name)
	}
	if len(want) > 0 {
		t.Errorf("faltan %v", want)
	}
}
