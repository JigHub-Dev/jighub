package web

import (
	"slices"
	"testing"
)

func TestListaDeNombresPegada(t *testing.T) {
	got := handleList(" @Ana, beto;\ncarla\r\n ana   @ ")
	if !slices.Equal(got, []string{"ana", "beto", "carla"}) {
		t.Fatalf("nombres: %v", got)
	}
}
