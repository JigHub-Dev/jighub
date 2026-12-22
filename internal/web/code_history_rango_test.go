package web

import (
	"testing"

	"jighub/internal/jigd"
)

// Del recuento de un rango enorme se guarda lo que se enseña: cuántos archivos fueron y los primeros.
func TestRangeHeadGuardaLaCabecera(t *testing.T) {
	d := rangeHead(jigd.Diff{Added: 3, Removed: 4, Files: make([]jigd.FileDiff, 5000)})
	if d.Added != 3 || d.Removed != 4 || d.Matching != 5000 || len(d.Files) != maxZoneChecks+1 || cap(d.Files) > 2*maxZoneChecks {
		t.Errorf("%+d %+d archivos=%d guardados=%d (%d)", d.Added, d.Removed, d.Matching, len(d.Files), cap(d.Files))
	}
}
