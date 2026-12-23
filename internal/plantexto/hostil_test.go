package plantexto

import (
	"strconv"
	"strings"
	"testing"
)

// Cientos de miles de tareas encadenadas no se miran una contra otra.
func TestParseTopeDeTareas(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 100_000; i++ {
		b.WriteString("[t" + strconv.Itoa(i) + "] x | tras: t" + strconv.Itoa(i+1) + "\n")
	}
	plan, problems := Parse(b.String())
	if len(plan.Tasks) != maxTasks || len(problems) > maxProblems || len(problems) == 0 {
		t.Fatalf("%d tareas y %d avisos", len(plan.Tasks), len(problems))
	}
}

func FuzzParse(f *testing.F) {
	f.Add("# T\n> d\n- [ ] [a] uno | tras: a, 2, 0, -1 | etiquetas: ,,\n[b] dos \\| | tras: a\n[a] otra")
	f.Add("x | tras: 99999999999999999999\n[] | : |\x00| talla:")
	f.Fuzz(func(t *testing.T, text string) {
		plan, _ := Parse(text)
		if len(plan.Tasks) > maxTasks {
			t.Fatalf("%d tareas", len(plan.Tasks))
		}
	})
}
