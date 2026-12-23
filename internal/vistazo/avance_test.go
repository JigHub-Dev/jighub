package vistazo

import (
	"testing"
	"time"

	"jighub/internal/issues"
	"jighub/internal/jigd"
)

// Cada línea va a la carpeta ocupada de su agente; la de quien no tiene ninguna queda suelta.
func TestByFolder(t *testing.T) {
	at := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	ana, codex := "Claude-Ana", "codex"
	folders := []jigd.Folder{{Folder: "p-1", Agent: &ana, State: "busy"}, {Folder: "p-2", Agent: &codex, State: "free"}}
	said, loose := ByFolder(folders, []issues.AgentLine{
		{Agent: "claude-ana", Line: "vieja", At: at},
		{Agent: "claude-ana", Line: "nueva", At: at.Add(time.Minute)},
		{Agent: "codex", Line: "sin carpeta", At: at},
	})
	if len(said) != 1 || said["p-1"].Line != "nueva" {
		t.Errorf("por carpeta: %v", said)
	}
	if len(loose) != 1 || loose[0].Agent != "codex" {
		t.Errorf("sueltas: %v", loose)
	}
}
