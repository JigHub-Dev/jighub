package proposals_test

import (
	"os"
	"testing"

	"jighub/internal/idioma"
)

// Las pruebas de este paquete comparan textos en español y sus cuentas no eligen idioma.
func TestMain(m *testing.M) {
	idioma.FijarPorOmision(idioma.ES)
	os.Exit(m.Run())
}
