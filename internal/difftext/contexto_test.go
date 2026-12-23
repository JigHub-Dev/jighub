package difftext

import (
	"strconv"
	"testing"
)

func TestWithContext(t *testing.T) {
	label := func(start, at int) string { return "en " + strconv.Itoa(start) + "/" + strconv.Itoa(at) }
	diff := "--- a/a.go\n+++ b/a.go\n@@ -10,3 +10,3 @@\n a\n-b\n+c\n d\n@@ -30,2 +30,1 @@\n e\n-f\n@@ -50 +49 @@ ya dice\n-g\n+h\n"
	want := "--- a/a.go\n+++ b/a.go\n@@ -10,3 +10,3 @@ en 10/11\n a\n-b\n+c\n d\n@@ -30,2 +30,1 @@ en 30/31\n e\n-f\n@@ -50 +49 @@ ya dice\n-g\n+h\n"
	if got := WithContext(diff, label); got != want {
		t.Errorf("%q", got)
	}
	if got := WithContext(diff, func(int, int) string { return "" }); got != diff {
		t.Errorf("sin nada que decir no se toca: %q", got)
	}
}
