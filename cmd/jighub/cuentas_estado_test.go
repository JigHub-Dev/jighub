package main

import (
	"context"
	"io"
	"testing"
)

func TestCuentasDesactivarPideUnaCuenta(t *testing.T) {
	for _, args := range [][]string{{"desactivar"}, {"reactivar", "a", "b"}} {
		if err := adminCuentas(context.Background(), nil, args, io.Discard); err == nil || err.Error() != usoCuentas {
			t.Errorf("%v: %v", args, err)
		}
	}
}
