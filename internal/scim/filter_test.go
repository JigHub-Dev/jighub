package scim

import (
	"strings"
	"testing"
)

func TestFiltroEq(t *testing.T) {
	ok := []struct {
		in   string
		want map[string]string
	}{
		{``, map[string]string{}},
		{`userName eq "ana@acme.com"`, map[string]string{"username": "ana@acme.com"}},
		{`USERNAME EQ "Ana@Acme.com"`, map[string]string{"username": "Ana@Acme.com"}},
		{`externalId eq "00u1abc"`, map[string]string{"externalid": "00u1abc"}},
		{`userName eq "a" and externalId eq "b"`, map[string]string{"username": "a", "externalid": "b"}},
		{`userName eq "con \"comillas\" y \\ barra"`, map[string]string{"username": `con "comillas" y \ barra`}},
		{`userName eq "a and b"`, map[string]string{"username": "a and b"}},
		{"  userName   eq   \"x\"  ", map[string]string{"username": "x"}},
	}
	for _, c := range ok {
		got, err := parseFilter(c.in, "username", "externalid", "id")
		if err != nil {
			t.Errorf("%q: %v", c.in, err)
			continue
		}
		if len(got) != len(c.want) {
			t.Errorf("%q: %v, se esperaba %v", c.in, got, c.want)
			continue
		}
		for k, v := range c.want {
			if got[k] != v {
				t.Errorf("%q: %s = %q, se esperaba %q", c.in, k, got[k], v)
			}
		}
	}
}

func TestFiltroRechazaLoQueNoEntiende(t *testing.T) {
	bad := map[string]string{
		`userName co "ana"`:                           "operador",
		`userName sw "ana"`:                           "operador",
		`userName eq "a" or externalId eq "b"`:        "and",
		`userName eq "a" and`:                         "termina en and",
		`not (userName eq "a")`:                       "atributo",
		`(userName eq "a")`:                           "atributo",
		`emails.value eq "a"`:                         "atributo",
		`userName eq ana`:                             "comillas",
		`userName eq "sin cerrar`:                     "cerrar",
		`userName eq`:                                 "valor",
		`userName`:                                    "operador",
		`userName eq "a" and userName eq "b"`:         "dos veces",
		`userName pr`:                                 "operador",
		`meta.lastModified gt "2024-01-01T00:00:00Z"`: "atributo",
	}
	for in, frag := range bad {
		_, err := parseFilter(in, "username", "externalid", "id")
		if err == nil {
			t.Errorf("%q debería rechazarse", in)
			continue
		}
		if !strings.Contains(err.Error(), frag) {
			t.Errorf("%q: el error %q debería mencionar %q", in, err, frag)
		}
	}
}
