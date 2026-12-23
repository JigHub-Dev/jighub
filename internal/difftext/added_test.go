package difftext

import (
	"slices"
	"testing"
)

func TestAdded(t *testing.T) {
	diff := "@@ -1,3 +1,5 @@\n a\n+b\n+c\n d\n e\n@@ -10 +12 @@\n-x\n+y\n\\ No newline at end of file\n"
	if got, want := Added(diff), []int32{2, 3, 12, 12}; !slices.Equal(got, want) {
		t.Errorf("Added = %v, quería %v", got, want)
	}
	for _, empty := range []string{"", "sin cabecera\n+no cuenta", "@@ -1 +0,0 @@\n-x"} {
		if got := Added(empty); len(got) != 0 {
			t.Errorf("Added(%q) = %v", empty, got)
		}
	}
}
