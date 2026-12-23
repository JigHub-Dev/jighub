package avisoentrada

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestClean(t *testing.T) {
	got, err := Clean("  Solo personal autorizado.\r\n\r\nSe registra la actividad.  \n")
	if err != nil || got != "Solo personal autorizado.\n\nSe registra la actividad." {
		t.Fatalf("%q %v", got, err)
	}
	if p := Paragraphs(got); !slices.Equal(p, []string{"Solo personal autorizado.", "Se registra la actividad."}) {
		t.Errorf("párrafos: %q", p)
	}
	for _, bad := range []string{"a\x00b", "a\u202eb", strings.Repeat("x", MaxRunes+1), "\xff"} {
		if _, err := Clean(bad); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q se admitió", bad[:min(len(bad), 10)])
		}
	}
	if got, err := Clean("   "); err != nil || got != "" {
		t.Errorf("vacío: %q %v", got, err)
	}
}
