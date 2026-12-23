package udiff

import "testing"

func FuzzParsePatch(f *testing.F) {
	f.Add("diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n-a\n+b\n", "a\n")
	f.Add("--- /dev/null\n+++ b/x\n@@ -0,0 +1 @@\n+a\n\\ No newline at end of file\n", "")
	f.Add("--- a/x\n+++ b/x\n@@ --9223372036854775808,9223372036854775807 +1,-1 @@\n a\n", "a\nb")
	f.Add("diff --git \nrename from ../a\nrename to .git/x\n@@\n", "")
	f.Fuzz(func(t *testing.T, patch, base string) {
		if len(patch) > 64<<10 || len(base) > 64<<10 {
			return
		}
		Apply(base, patch)
		files, err := ParsePatch(patch)
		if err != nil {
			return
		}
		for _, file := range files {
			if err := ValidPath(file.Path); err != nil {
				t.Fatalf("ruta que no vale: %v", err)
			}
			if file.OldPath != "" && ValidPath(file.OldPath) != nil {
				t.Fatalf("ruta vieja que no vale: %q", file.OldPath)
			}
			Apply(base, file.Hunks)
		}
	})
}
