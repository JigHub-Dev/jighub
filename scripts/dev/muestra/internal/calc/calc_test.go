package calc

import (
	"errors"
	"math"
	"testing"
)

func TestEvaluar(t *testing.T) {
	casos := []struct {
		expr string
		want float64
	}{
		{"1 + 2", 3},
		{"2 * (3 + 4)", 14},
		{"10 / 4", 2.5},
		{"-3 + 5", 2},
		{"2 * 3 + 4 * 5", 26},
	}
	for _, c := range casos {
		t.Run(c.expr, func(t *testing.T) {
			got, err := Evaluar(c.expr)
			if err != nil {
				t.Fatalf("error inesperado: %v", err)
			}
			if math.Abs(got-c.want) > 1e-9 {
				t.Fatalf("%q = %v, quería %v", c.expr, got, c.want)
			}
		})
	}
}

func TestDivisionPorCero(t *testing.T) {
	if _, err := Evaluar("1 / 0"); !errors.Is(err, ErrDivisionPorCero) {
		t.Fatalf("quería ErrDivisionPorCero, llegó %v", err)
	}
}

func TestErrores(t *testing.T) {
	for _, expr := range []string{"", "2 +", "(1 + 2", "3 $ 4", "1 2"} {
		if _, err := Evaluar(expr); err == nil {
			t.Errorf("%q debería dar error", expr)
		}
	}
}
