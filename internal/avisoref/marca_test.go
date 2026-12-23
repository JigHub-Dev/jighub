package avisoref

import (
	"net/url"
	"testing"
)

func TestLaMarcaDeUnAvisoConservaElEnlace(t *testing.T) {
	for link, want := range map[string]string{
		"":                                       "",
		"/o/p":                                   "/o/p?de_aviso=1",
		"https://jh.example/o/p/issues/3#c-1a2b": "https://jh.example/o/p/issues/3?de_aviso=c-1a2b#c-1a2b",
		"/o/p/preguntas?contestar=a&opcion=1#p-a": "/o/p/preguntas?contestar=a&opcion=1&de_aviso=p-a#p-a",
		"/o/p/cambio/1#archivo=a%2Fb.go&linea=n3": "/o/p/cambio/1?de_aviso=1#archivo=a%2Fb.go&linea=n3",
		"/o/p/troncos?tronco=v1#incidente-4":      "/o/p/troncos?tronco=v1&de_aviso=incidente-4#incidente-4",
	} {
		if got := Marked(link); got != want {
			t.Errorf("Marked(%q) = %q; se esperaba %q", link, got, want)
		}
	}
	for _, c := range []struct {
		raw, rest, frag string
		marked          bool
	}{
		{"", "", "", false},
		{"q=a%20b&x", "q=a%20b&x", "", false},
		{"de_aviso=1", "", "", true},
		{"q=a%20b&de_aviso=c-1&z=+", "q=a%20b&z=+", "c-1", true},
		{"de_aviso=//otro.example", "", "", true},
		{"de_aviso=a%0d%0aSet-Cookie", "", "", true},
	} {
		clean, frag, marked := Unmarked(url.URL{Path: "/o/p", RawQuery: c.raw})
		if clean.RawQuery != c.rest || clean.Path != "/o/p" || frag != c.frag || marked != c.marked {
			t.Errorf("Unmarked(%q) = %q %q %v", c.raw, clean.RawQuery, frag, marked)
		}
	}
}
