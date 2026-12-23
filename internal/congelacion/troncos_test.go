package congelacion

import (
	"context"
	"errors"
	"testing"
)

func TestBlocksJig(t *testing.T) {
	says := func(ok bool, err error) func(context.Context) (bool, error) {
		return func(context.Context) (bool, error) { return ok, err }
	}
	for _, c := range []struct {
		name  string
		s     *Service
		trunk string
		want  bool
	}{
		{"por socket nada", &Service{TrunkScope: says(true, nil)}, "", false},
		{"todo el proyecto", &Service{ByNetwork: true}, "", true},
		{"un tronco, jig viejo", &Service{ByNetwork: true, TrunkScope: says(false, nil)}, "v1", false},
		{"un tronco, no se sabe", &Service{ByNetwork: true, TrunkScope: says(true, errors.New("x"))}, "v1", false},
		{"un tronco, jig que lo entiende", &Service{ByNetwork: true, TrunkScope: says(true, nil)}, "v1", true},
	} {
		if got := c.s.BlocksJig(context.Background(), c.trunk); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
