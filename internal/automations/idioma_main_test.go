package automations_test

import (
	"os"
	"testing"

	"jighub/internal/idioma"
)

// Las pruebas de este paquete comparan textos en español.
func TestMain(m *testing.M) { idioma.FijarPorOmision(idioma.ES); os.Exit(m.Run()) }
