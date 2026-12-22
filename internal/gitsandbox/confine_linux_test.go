package gitsandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfineKeepsGitInItsFolder(t *testing.T) {
	mine, other := t.TempDir(), t.TempDir()
	secret := filepath.Join(other, "secreto")
	if err := os.WriteFile(secret, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	result := make(chan []string, 1)
	go func() { // el hilo encerrado muere con esta gorutina: no contamina las demás pruebas
		var bad []string
		if err := confine([]string{mine}); err != nil {
			result <- []string{"sin landlock: " + err.Error()}
			return
		}
		if _, err := os.ReadFile(secret); err == nil {
			bad = append(bad, "leyó lo ajeno")
		}
		if os.WriteFile(secret, []byte("y"), 0o600) == nil {
			bad = append(bad, "escribió lo ajeno")
		}
		if err := os.WriteFile(filepath.Join(mine, "propio"), []byte("x"), 0o600); err != nil {
			bad = append(bad, "no escribe lo suyo: "+err.Error())
		}
		result <- bad
	}()
	bad := <-result
	if len(bad) == 1 && strings.HasPrefix(bad[0], "sin landlock") {
		t.Skip(bad[0])
	}
	if len(bad) > 0 {
		t.Fatal(bad)
	}
}
