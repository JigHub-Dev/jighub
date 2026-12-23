package main

import (
	"strings"
	"testing"
)

func TestIntegridadRechazaLoQueNoConoce(t *testing.T) {
	for _, args := range [][]string{{"sobra"}, {"--otra"}} {
		var b strings.Builder
		if err := adminIntegridad(args, &b); err == nil || err.Error() != usoIntegridad || b.Len() != 0 {
			t.Errorf("%v: %v %q", args, err, b.String())
		}
	}
}
