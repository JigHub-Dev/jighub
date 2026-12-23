package difftext

import "testing"

func FuzzDiff(f *testing.F) {
	f.Add("@@ -1,2 +1,2 @@\n-a\n+ a\n b\n", true, 0)
	f.Add("@@ -9223372036854775807,-1 +-9223372036854775808,9223372036854775807 @@\n\\\n+\n", true, 1)
	f.Fuzz(func(t *testing.T, diff string, spaces bool, context int) {
		if len(diff) > 64<<10 {
			return
		}
		Trim(diff, spaces, context)
		Number(diff)
		Added(diff)
	})
}
