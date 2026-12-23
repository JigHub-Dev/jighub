package mcpsrv

import (
	"slices"
	"testing"
)

func TestListEntriesTopeDeNombres(t *testing.T) {
	half := slices.Repeat([]string{"a"}, maxListEntries/2)
	if err := listEntries("", half, half); err != nil {
		t.Fatalf("justo el tope tiene que valer: %v", err)
	}
	if err := listEntries("", half, append(slices.Clone(half), "b")); err == nil {
		t.Fatal("uno más que el tope entre las dos listas no puede valer")
	}
}
