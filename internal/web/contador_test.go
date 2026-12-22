package web_test

import (
	"strconv"
	"strings"
	"testing"
)

// El contador de la cabecera se queda en «99+».
func TestHeaderBadgeIsCapped(t *testing.T) {
	b := newBandeja(t)
	for i := range 101 {
		b.add(t, b.p, "aprobacion", "A"+strconv.Itoa(i)+" espera aprobación")
	}
	if page := b.page(t, ""); !strings.Contains(page, "99+") {
		t.Error("no se ve «99+»")
	}
}
