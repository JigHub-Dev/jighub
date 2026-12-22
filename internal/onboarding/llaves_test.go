package onboarding

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Una llave que quedó de un proceso muerto se borra; la que puede estar en uso y lo ajeno, no.
func TestSweepKeysRemovesOnlyOldOnes(t *testing.T) {
	dir := t.TempDir()
	old := time.Now().Add(-3 * time.Hour)
	for name, when := range map[string]time.Time{"jighub-ssh-vieja": old, "jighub-ssh-nueva": time.Now(), "otra-cosa": old} {
		path := filepath.Join(dir, name)
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	(&Service{KeyDir: dir}).sweepKeys(time.Now().Add(-keyMaxAge))
	left, _ := filepath.Glob(filepath.Join(dir, "*"))
	if len(left) != 2 {
		t.Fatalf("quedan %v", left)
	}
	if _, err := os.Stat(filepath.Join(dir, "jighub-ssh-vieja")); !os.IsNotExist(err) {
		t.Fatal("la llave olvidada sigue ahí")
	}
}
