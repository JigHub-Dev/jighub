package yamlguard

import (
	"errors"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestParseRechazaRepetidas(t *testing.T) {
	// 32.000 claves iguales en 64 KiB: yaml.v3 apuntaría unos quinientos millones de errores.
	var typed *yaml.TypeError
	_, err := Parse([]byte("{"+strings.Repeat("a,", 32_000)+"a}"), 100_000)
	if !errors.As(err, &typed) || len(typed.Errors) != maxRepeated {
		t.Fatalf("%v", err)
	}
	if _, err := Parse([]byte("x:\n- {b: 1, b: 2}\n"), 10); !errors.As(err, &typed) || !strings.Contains(typed.Errors[0], `mapping key "b" already defined at line 2`) {
		t.Fatalf("%v", err)
	}
	if _, err := Parse([]byte("{a: 1, b: 2, c: 3}"), 2); !errors.Is(err, errTooManyKeys) {
		t.Fatalf("%v", err)
	}
	if doc, err := Parse([]byte("a: {b: 1}\nb: 2\n"), 10); err != nil || doc.IsZero() {
		t.Fatalf("%v", err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add([]byte("a: &x {b: 1, c: [*x]}\n<<: *x\n"))
	f.Add([]byte("{" + strings.Repeat("? [] : 1, ", 50) + "}"))
	f.Add([]byte("a: &a [1,1,1,1,1,1,1,1,1]\nb: &b [*a,*a,*a,*a,*a,*a,*a,*a,*a]\nc: [*b,*b,*b,*b,*b,*b,*b,*b,*b]\n"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64<<10 {
			return
		}
		doc, err := Parse(data, 1000)
		if err != nil || doc.IsZero() {
			return
		}
		var v any
		_ = doc.Decode(&v) // puede fallar, pero no tumbar el proceso ni quedarse
	})
}
