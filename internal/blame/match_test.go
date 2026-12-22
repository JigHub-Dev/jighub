package blame

import (
	"context"
	"errors"
	"math/rand"
	"testing"
	"time"
)

func lcsLen(a, b []int32) int {
	dp := make([][]int, len(a)+1)
	for i := range dp {
		dp[i] = make([]int, len(b)+1)
	}
	for i := 1; i <= len(a); i++ {
		for j := 1; j <= len(b); j++ {
			if a[i-1] == b[j-1] {
				dp[i][j] = dp[i-1][j-1] + 1
			} else {
				dp[i][j] = max(dp[i-1][j], dp[i][j-1])
			}
		}
	}
	return dp[len(a)][len(b)]
}

func TestMatchIsOptimalAndConsistent(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	for iter := 0; iter < 400; iter++ {
		a := make([]int32, rng.Intn(40))
		b := make([]int32, rng.Intn(40))
		for i := range a {
			a[i] = int32(rng.Intn(6))
		}
		for i := range b {
			b[i] = int32(rng.Intn(6))
		}
		m, err := Match(context.Background(), a, b)
		if err != nil {
			t.Fatal(err)
		}
		n, last := 0, -1
		for j, i := range m {
			if i < 0 {
				continue
			}
			if a[i] != b[j] || i <= last {
				t.Fatalf("coincidencia inválida a=%v b=%v m=%v", a, b, m)
			}
			last = i
			n++
		}
		if want := lcsLen(a, b); n != want {
			t.Fatalf("LCS %d, quería %d (a=%v b=%v)", n, want, a, b)
		}
	}
}

func TestMatchHugeRewriteTerminates(t *testing.T) {
	a := make([]int32, 6000)
	b := make([]int32, 6000)
	for i := range a {
		a[i] = int32(i)
		b[i] = int32(i + 100000)
	}
	m, err := Match(context.Background(), a, b)
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range m {
		if i != -1 {
			t.Fatal("no debía coincidir nada")
		}
	}
}

// Ataque: largas rachas de líneas iguales con los extremos distintos (para que no se recorten) hacen que cada diagonal recorra el
// archivo entero.
func TestMatchRepeatedLinesHitsWorkCap(t *testing.T) {
	a := make([]int32, 100_000)
	b := make([]int32, 100_000)
	for i := range a {
		a[i], b[i] = 1, 1
		if i%500 == 0 {
			b[i] = 2
		}
	}
	a[0], b[len(b)-1] = 3, 4
	start := time.Now()
	if _, err := Match(context.Background(), a, b); err != nil && !errors.Is(err, ErrTooCostly) {
		t.Fatal(err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("tardó %s", d)
	}
}

func TestMatchCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Match(ctx, []int32{1, 2}, []int32{3, 4}); !errors.Is(err, ErrTooCostly) {
		t.Fatalf("con el contexto cancelado: %v", err)
	}
}
