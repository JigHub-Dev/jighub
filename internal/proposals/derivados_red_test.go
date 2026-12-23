package proposals

import "testing"

func TestCuantoLeFaltaAUnDerivado(t *testing.T) {
	for _, c := range []struct {
		synced, tip uint64
		n           int
		known       bool
	}{{0, 9, 0, false}, {4, 0, 0, false}, {4, 9, 5, true}, {9, 9, 0, true}, {12, 9, 0, true}} {
		if n, known := behindOrigin(c.synced, c.tip); n != c.n || known != c.known {
			t.Errorf("behindOrigin(%d, %d) = %d, %v", c.synced, c.tip, n, known)
		}
	}
}
