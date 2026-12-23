package md

import (
	"strings"
	"testing"
)

// Emparejar de una pasada dice lo mismo que mirar hacia atrás: con corchetes anidados, escapados y sin abrir.
func TestImageBrackets(t *testing.T) {
	src := []byte(`![a](1) [b](2) ![c [d](3) e](4) \![f](5) !\[g](6) ](7) !\\[h](8) ![i\](9) ![[j]](10)`)
	images := imageBrackets(src)
	var got []string
	for i := 0; i+1 < len(src); i++ {
		if src[i] == ']' && src[i+1] == '(' && !escaped(src, i) {
			if images[i] {
				got = append(got, "i")
			} else {
				got = append(got, "-")
			}
		}
	}
	// 1 y 4 son imágenes (3 es un enlace dentro de la 4); 5 escapa el «!», 6 el «[», 7 no abre, delante del «[» de 8 no hay «!»,
	// el «]» de 9 va escapado y 10 es una imagen con corchetes dentro.
	if s := strings.Join(got, ""); s != "i--i----i" {
		t.Fatalf("imágenes %q", s)
	}
}

func FuzzWikiRefs(f *testing.F) {
	f.Add("[![a](a.png)](b) [[c]] <img src=x alt=y>\n\n[d]: <e>\n")
	f.Add("<div>\n> <img src='a'>\n</div>\n$a](b)$ `](c)`")
	f.Add("](](](((((\\](<\n[^]: x")
	f.Fuzz(func(t *testing.T, src string) {
		if tooCostly([]byte(src)) {
			return
		}
		refs, err := wikiRefsHere(src)
		if err != nil {
			return
		}
		end := 0
		for _, r := range refs {
			// Quien los usa corta el texto entre uno y el siguiente.
			if r.Start < end || r.End < r.Start || r.End > len(src) {
				t.Fatalf("fuera de orden o de rango: %+v tras %d", r, end)
			}
			end = r.End
		}
	})
}

func FuzzLinksToLines(f *testing.F) {
	f.Add("ver /o/p/archivo/a.go#L1-L3 y <https://x/o/p/archivo/@2/a.go#L9>")
	f.Add("/o/p/archivo/%zz#L0 /o/p/archivo/a.go#L9999999999-2")
	f.Fuzz(func(t *testing.T, src string) {
		for _, s := range LinksToLines(src, "o", "p", "", "a.go") {
			if s.From < 1 || s.To < s.From {
				t.Fatalf("tramo imposible: %+v", s)
			}
		}
	})
}
