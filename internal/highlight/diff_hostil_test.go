package highlight

import (
	"context"
	"strings"
	"testing"
)

func FuzzDiff(f *testing.F) {
	f.Add("a.go", "@@ -1 +1 @@\n-x := \"\r\n+/* \n")
	f.Add("s", "--- a/s\n+++ b/s\n@@ -0,0 +1,2 @@\n+#!/bin/sh\n+echo <<EOF\n")
	f.Add("a.md", "@@\n+```\n\\\n \n-\n")
	f.Fuzz(func(t *testing.T, name, diff string) {
		if len(diff) > 16<<10 || len(name) > 255 {
			return
		}
		if out := Diff(context.Background(), name, "", diff); out != nil && len(out) != strings.Count(diff, "\n")+1 {
			t.Fatalf("%d líneas de color para %d del diff", len(out), strings.Count(diff, "\n")+1)
		}
	})
}
