package web

import "testing"

func TestSoloAvisaAlProtegerMas(t *testing.T) {
	zona := "[[approval.zones]]\nname = \"pagos\"\npaths = [\"pagos/**\"]\n"
	for _, c := range []struct {
		name, before, after string
		want                bool
	}{
		{"zona nueva", "[verify]\nenabled = true\n", "[verify]\nenabled = true\n" + zona, true},
		{"la misma zona y otra cosa", zona, zona + "[verify]\nenabled = true\n", false},
		{"una ruta más", zona, zona + "[[approval.zones]]\nname = \"a\"\npaths = [\"a/**\"]\n", true},
		{"quitar la zona", zona, "", false},
		{"comandos vacíos", "", "[approval]\ncommands = []\n", false},
		{"comentada", "", "# [approval]\n# commands = [\"check\"]\n", false},
		{"clave con punto", "", "approval.commands = [\"check\"]\n", true},
	} {
		if got := addsProtection(c.before, c.after); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
