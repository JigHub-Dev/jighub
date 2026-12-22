package conv

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

// Al importar no sobrevive ningún identificador de imagen de fuera, se escriba como se escriba.
func TestNingunaImagenAjenaSobrevive(t *testing.T) {
	mine, here := uuid.New(), uuid.New()
	other := uuid.New()
	to := func(id uuid.UUID) (uuid.UUID, bool) { return here, id == mine }
	for _, ref := range []string{
		"-/imagen/" + other.String(),
		"-/imagen/" + strings.ToUpper(other.String()),
		"-/imagen/" + strings.ReplaceAll(other.String(), "-", ""),
		"-/imagen/urn:uuid:" + other.String(),
		"-/imagen/%7B" + other.String() + "%7D",
		"-/imagen%2F" + other.String(),
		"https://otra.ejemplo/a/b/-/imagen/" + other.String(),
		"../../otra/cosa/issues/-/imagen/" + other.String(),
	} {
		out, lost := RewriteImageRefs("![x]("+ref+")", to)
		low := strings.ToLower(strings.ReplaceAll(out, "-", ""))
		if lost != 1 || strings.Contains(low, strings.ReplaceAll(other.String(), "-", "")) || len(ImageRefs(out)) != 0 {
			t.Errorf("%s: %q (%d)", ref, out, lost)
		}
	}
	out, lost := RewriteImageRefs("![a](-/imagen/"+mine.String()+")", to)
	if lost != 0 || out != "![a]("+IssueImagePath(here)+")" {
		t.Errorf("la que sí viene: %q (%d)", out, lost)
	}
}
