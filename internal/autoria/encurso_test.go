package autoria

import (
	"testing"

	"jighub/internal/jigd"
)

func TestQuienCambiaUnaRutaAhora(t *testing.T) {
	ana, bot, task := "ana", "bot", "arreglar"
	got := InProgress([]jigd.Folder{
		{Agent: &ana, Paths: []string{"src/a.go", "srcfoo"}, BaseTx: 4},
		{Agent: &bot, Task: &task, Paths: []string{"src/b.go", "src/c.go"}},
		{Agent: &ana, Paths: []string{"docs/x.md"}},
		{Paths: nil},
	}, "src")
	if len(got) != 2 || got[0].Agent != "bot" || got[0].Task != "arreglar" || got[0].Total != 2 || got[1].Total != 1 || got[1].BaseTx != 4 {
		t.Errorf("en curso: %+v", got)
	}
}
