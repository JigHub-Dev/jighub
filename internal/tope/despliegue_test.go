package tope

import (
	"errors"
	"io/fs"
	"os"
	"regexp"
	"runtime/debug"
	"strconv"
	"testing"
)

// El proceso de la instalación arranca con el MemoryMax de su unidad y el GOMEMLIMIT que escribe el guion del servidor: con
// los dos salen dos pintores y la suma cabe. Con el mínimo de una instalación propia, uno.
func TestRepartoDeNuestraInstalacion(t *testing.T) {
	script, err := os.ReadFile("../../deploy/linux/jighub-servidor.sh")
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("este árbol no trae deploy/linux")
	}
	if err != nil {
		t.Fatal(err)
	}
	figure := func(re string) int64 {
		m := regexp.MustCompile(re).FindSubmatch(script)
		if m == nil {
			t.Fatalf("el guion ya no dice %s", re)
		}
		n, err := strconv.ParseInt(string(m[1]), 10, 64)
		if err != nil {
			t.Fatal(err)
		}
		return n << 20
	}
	limit := figure(`(?s)bin/jighub serve\n.*?\nMemoryMax=(\d+)M\n`) // el de la unidad de jighub
	old := debug.SetMemoryLimit(figure(`echo "GOMEMLIMIT=(\d+)MiB"`))
	defer debug.SetMemoryLimit(old)
	for _, c := range []struct {
		limit    int64
		painters int
	}{{limit, 2}, {MinLimit, 1}} {
		children := int64(Painters(c.limit)) * PainterMemory
		m := NewMemory(autoBudget())
		m.setAside(children, c.limit)
		caches := Declarable(c.limit) - unclaimed(c.limit) - BodyMemory
		sum := caches + BodyMemory + children + m.Total()
		t.Logf("MemoryMax %d MiB: %d pintores, memorias %d, pesado %d, suma %d de %d", c.limit>>20, Painters(c.limit), caches>>20,
			m.Total()>>20, sum>>20, Declarable(c.limit)>>20)
		if Painters(c.limit) != c.painters || sum > Declarable(c.limit) || m.Total() < MinTotal {
			t.Errorf("MemoryMax %d MiB: %d pintores (se esperaban %d), suma %d MiB, pesado %d MiB", c.limit>>20, Painters(c.limit),
				c.painters, sum>>20, m.Total()>>20)
		}
	}
}
