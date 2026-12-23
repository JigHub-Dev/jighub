package conv

import (
	"strings"
	"testing"
)

func TestCommentable(t *testing.T) {
	const diff = "@@ -1,2 +1,3 @@\n a\n+b\n c\n@@ -20 +21 @@\n-x\n+y\n"
	for side, want := range map[string]string{"new": "1-3, 21", "old": "1-2, 20", "mid": ""} {
		if got := Commentable(diff, side); got != want {
			t.Errorf("Commentable(%q) = %q, se esperaba %q", side, got, want)
		}
	}
	if got := AnchorHint(diff, "x.go", "new"); !strings.Contains(got, "1-3, 21") {
		t.Errorf("la pista no dice las líneas: %q", got)
	}
	if got := AnchorHint("", "x.go", "new"); !strings.Contains(got, "no está entre los archivos") {
		t.Errorf("la pista de un archivo ajeno al cambio: %q", got)
	}
}
