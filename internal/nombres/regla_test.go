package nombres

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestElLargoSeCuentaEnCaracteres(t *testing.T) {
	r := Nueva(`^[\p{L}0-9][\p{L}0-9._/-]*$`, 64)
	for s, want := range map[string]bool{
		"": false, "a": true, ".a": false, "a b": false, "a\n": false, "\xff": false, "robot/ñandú-2": true,
		strings.Repeat("語", 64): true, strings.Repeat("語", 65): false, strings.Repeat("a", 64): true, strings.Repeat("a", 65): false,
	} {
		if got := r.MatchString(s); got != want {
			t.Errorf("%q: %v", s, got)
		}
	}
}

// Una clase de letras de Unicode repetida con tope ocupa más de 1 MB en cada proceso, también quieto.
func TestNadieRepiteLasLetrasDeUnicodeConTope(t *testing.T) {
	larga := regexp.MustCompile(`\\p\{[LMN][a-z]?\}[^\]` + "`" + `]*\]\{\d+,(\d+)\}`)
	n := 0
	for _, dir := range []string{"../../internal", "../../cmd"} {
		if err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			n++
			for _, m := range larga.FindAllSubmatch(b, -1) {
				if max, _ := strconv.Atoi(string(m[1])); max > 8 {
					t.Errorf("%s: %s: usa nombres.Nueva", p, m[0])
				}
			}
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if n < 500 {
		t.Fatalf("solo se miraron %d archivos", n)
	}
}
