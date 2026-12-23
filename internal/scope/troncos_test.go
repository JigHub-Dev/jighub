package scope_test

import (
	"slices"
	"strings"
	"testing"

	"jighub/internal/scope"
)

func TestLandPorTronco(t *testing.T) {
	name, op, trunk, ok := scope.Parse("project:demo:land:propuesta/3")
	if !ok || name != "demo" || op != scope.Land || trunk != "propuesta/3" {
		t.Fatal(name, op, trunk, ok)
	}
	for _, bad := range []string{"all:land", "project:demo:read:v1", "project:demo:land:V1", "project:demo:land:", "project:demo:land:a:b"} {
		if _, _, _, ok := scope.Parse(bad); ok {
			t.Errorf("%q no es un alcance de proyecto", bad)
		}
	}
	// Un tronco llamado «read» no es un permiso de leer.
	if scope.IsRead("project:demo:land:read") || !scope.IsRead("project:demo:read") || !scope.IsRead("all:read") {
		t.Fatal("IsRead")
	}
	if scope.ValidTrunk("") || scope.ValidTrunk("a:b") || scope.ValidTrunk(strings.Repeat("a", 65)) || !scope.ValidTrunk("v1.2/x_y-z") {
		t.Fatal("ValidTrunk")
	}
}

func TestIntersectNuncaDaMas(t *testing.T) {
	whole, one, other := "project:demo:land", "project:demo:land:v1", "project:demo:land:v2"
	for _, c := range []struct {
		a, b, want []string
	}{
		{[]string{whole}, []string{one}, []string{one}},
		{[]string{one}, []string{whole}, []string{one}},
		{[]string{one, other}, []string{other}, []string{other}},
		{[]string{one}, []string{other}, nil},
		{[]string{whole}, []string{"project:otro:land:v1"}, nil},
		{[]string{"project:demo:read"}, []string{one}, nil},
	} {
		if got := scope.Intersect(c.a, c.b); !slices.Equal(got, c.want) {
			t.Errorf("%v con %v: %v", c.a, c.b, got)
		}
	}
}
