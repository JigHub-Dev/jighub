package difftext

import (
	"slices"
	"testing"
)

func TestNumber(t *testing.T) {
	got := Number("--- a/x\n+++ b/x\n@@ -9,3 +10,3 @@ func f()\n a\n--- menos\n++++ más\n b\n\\ No newline at end of file\n--- a/y\n+++ b/y\n@@ -0,0 +1 @@\n+uno\n")
	want := []string{"--- a/x", "+++ b/x", "@@ -9,3 +10,3 @@ func f()",
		"   9   10  a", "  10      --- menos", "       11 ++++ más", "  11   12  b", `\ No newline at end of file`,
		"--- a/y", "+++ b/y", "@@ -0,0 +1 @@", "        1 +uno"}
	if !slices.Equal(got, want) {
		t.Errorf("Number:\n%q\nse esperaba\n%q", got, want)
	}
	if Number("") != nil {
		t.Error("un diff vacío no da líneas")
	}
}
