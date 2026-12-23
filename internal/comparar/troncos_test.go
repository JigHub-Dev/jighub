package comparar_test

import (
	"context"
	"slices"
	"strings"
	"testing"

	"jighub/internal/comparar"
)

// Cada lado se fija en la punta de su tronco, y un tronco que no existe se dice.
func TestCompararPinEnUnTronco(t *testing.T) {
	r := &repos{}
	p := target("p")
	side, err := comparar.PinTrunk(context.Background(), r, p, "v1", 0)
	if err != nil || side.Ref() != "v1@4" {
		t.Fatalf("punta de v1: %q %v", side.Ref(), err)
	}
	if side, err = comparar.PinTrunk(context.Background(), r, p, "principal", 0); err != nil || side.Trunk != "" || side.Ref() != "@9" {
		t.Fatalf("principal: %q %v", side.Ref(), err)
	}
	if _, err = comparar.PinTrunk(context.Background(), r, p, "v1", 5); err == nil || !strings.Contains(err.Error(), "va en v1@4") {
		t.Fatalf("más allá de la punta: %v", err)
	}
	if _, err = comparar.PinTrunk(context.Background(), r, p, "v9", 0); err == nil || !strings.Contains(err.Error(), "no hay un tronco") {
		t.Fatalf("tronco que no existe: %v", err)
	}
}

// El mismo @N en dos troncos son dos cambios: entre troncos no se salta ninguna carpeta.
func TestCompararEntreTroncosAbreTodo(t *testing.T) {
	r := &repos{files: map[string]map[string]file{"p": {"lib/a": {"a", 3}}}}
	p := target("p")
	pr := pair(p, p)
	pr.Head.Trunk = "v1"
	res, err := comparar.Walk(context.Background(), r, pr)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Files) != 0 || !slices.Contains(r.listed, "p:lib") {
		t.Fatalf("archivos %q, abiertas %q", names(res.Files), r.listed)
	}
}
