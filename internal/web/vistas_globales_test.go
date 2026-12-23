package web

import (
	"testing"

	"jighub/internal/issues"
	"jighub/internal/web/vistas/vbase"
)

func TestSavedViewActive(t *testing.T) {
	views := []issues.View{{Name: "a", Search: "is:open asignado:yo"}}
	if v, ok := vbase.SavedViewActive(views, "is:open asignado:yo"); !ok || v.Name != "a" {
		t.Fatal("la activa es la de la misma búsqueda")
	}
	if _, ok := vbase.SavedViewActive(views, "is:open"); ok {
		t.Fatal("otra búsqueda no está guardada")
	}
	for _, err := range []error{issues.ErrViewTaken, issues.ErrViewLimit, issues.ErrFilterName, issues.ErrFilterSearch} {
		if _, ok := flashTexts[savedViewFlash(err)]; !ok {
			t.Errorf("sin aviso para %v", err)
		}
	}
}
