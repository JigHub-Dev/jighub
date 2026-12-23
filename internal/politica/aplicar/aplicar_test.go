package aplicar

import (
	"testing"

	"jighub/internal/politica"
)

func TestLoosensAndCheck(t *testing.T) {
	text := func(s string) *string { return &s }
	flag := func(b bool) *bool { return &b }
	days := func(n int) *int { return &n }
	strict := politica.Limits{MaxVisibility: politica.Internal, PrivateMode: true, MaxTokenDays: 30}
	for name, c := range map[string]struct {
		change  Change
		loosens bool
	}{
		"cerrar más":        {Change{MaxVisibility: text("private"), MaxTokenDays: days(7)}, false},
		"igual":             {Change{PrivateMode: flag(true), MaxTokenDays: days(30)}, false},
		"más visible":       {Change{MaxVisibility: text("public")}, true},
		"quitar el privado": {Change{PrivateMode: flag(false)}, true},
		"tokens más largos": {Change{MaxTokenDays: days(60)}, true},
		"sin tope de días":  {Change{MaxTokenDays: days(0)}, true},
	} {
		if err := c.change.Check(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got := Loosens(strict, c.change.On(strict)); got != c.loosens {
			t.Errorf("%s: %v", name, got)
		}
	}
	for name, c := range map[string]Change{"nada": {}, "palabra": {MaxVisibility: text("publico")}, "días": {MaxTokenDays: days(91)}, "negativos": {MaxTokenDays: days(-1)}} {
		if c.Check() == nil {
			t.Errorf("%s se admitió", name)
		}
	}
}
