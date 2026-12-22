package index

import (
	"strings"
	"testing"
)

func TestSearchableNotes(t *testing.T) {
	if got := SearchableNotes("uno\r\ndos\x00"); got != "uno\ndos" {
		t.Errorf("%q", got)
	}
	secret := "AKIA" + "Q7ZM4KXW2PLR9TBN" // no la de ejemplo de AWS: el detector la deja pasar a propósito
	if got := SearchableNotes("la clave es " + secret); strings.Contains(got, secret) {
		t.Errorf("la clave quedó sin tapar: %q", got)
	}
	if got := SearchableNotes(strings.Repeat("ñ", MaxNotes)); len(got) > MaxNotes {
		t.Errorf("sin recortar: %d", len(got))
	}
}
