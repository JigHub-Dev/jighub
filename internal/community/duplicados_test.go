package community_test

import (
	"testing"

	"jighub/internal/community"
)

func TestPosiblesDuplicados(t *testing.T) {
	all := []community.DuplicateCandidate{
		{Number: 1, Title: "El inicio de sesión falla en el móvil", Open: false},
		{Number: 2, Title: "Añadir tema oscuro"},
		{Number: 3, Title: "Fallan las sesiones al iniciar en móviles", Open: true},
		{Number: 4, Title: "Actualizar dependencias", Open: true},
		{Number: 5, Title: "El móvil se ve mal", Open: true},
	}
	got := community.RankDuplicates("Falla iniciar sesión desde el móvil", all)
	if len(got) == 0 || len(got) > 2 {
		t.Fatalf("esperaba los de sesión y móvil: %+v", got)
	}
	for _, c := range got {
		if c.Number != 1 && c.Number != 3 {
			t.Errorf("no se parece: %+v", c)
		}
	}
	for _, title := range []string{"", "el de la", "Exportar a PDF"} {
		if got := community.RankDuplicates(title, all); len(got) != 0 {
			t.Errorf("%q no se parece a ninguno: %+v", title, got)
		}
	}
}
