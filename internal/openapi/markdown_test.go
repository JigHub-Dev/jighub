package openapi

import (
	"strings"
	"testing"
)

func TestMarkdown(t *testing.T) {
	out, err := Markdown([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	for _, want := range []string{"# Tienda 1\\.2\n", "## GET ` /pedidos/{id} `\n", "- ` id ` (en path, ` string (uuid) `, obligatorio)\n", "## DELETE ` /pedidos/{id} `\n\n**Obsoleta.**", "## Esquema ` Pedido `"} {
		if !strings.Contains(s, want) {
			t.Errorf("falta %q en\n%s", want, s)
		}
	}
	if got := plain("[x](http://a)\n<b>"); got != `\[x\]\(http\:\/\/a\) \<b\>` {
		t.Error(got)
	}
}

func TestName(t *testing.T) {
	for p, want := range map[string]bool{"api/openapi.yaml": true, "Swagger.JSON": true, "tienda.openapi.yml": true, "openapi.md": false, "miopenapi.yaml": false} {
		if Name(p) != want {
			t.Errorf("%s: %v", p, !want)
		}
	}
}
