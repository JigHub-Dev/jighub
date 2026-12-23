package dbtest_test

import (
	"testing"

	"jighub/internal/dbtest"
)

// Las migraciones se aplican en una base vacía. La batería la corre antes que las demás: así copian la plantilla que deja
// en vez de migrar cada parte la suya a la vez.
func TestPlantilla(t *testing.T) {
	dbtest.Pool(t)
}
