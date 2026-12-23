package web

import "testing"

func TestNombresDelZipDeUnaEjecucion(t *testing.T) {
	used := map[string]bool{}
	for _, c := range [][2]string{
		{"bin/jig", "bin/jig"}, {"../../etc/passwd", "etc/passwd"}, {`..\..\win.exe`, "win.exe"}, {"/abs/x.log", "abs/x.log"},
		{"a:b\x01.txt", "a_b_.txt"}, {"", "archivo"}, {"log.txt", "log.txt"}, {"LOG.txt", "LOG-2.txt"}, {"./log.txt", "log-3.txt"},
	} {
		if got := zipEntryName(used, c[0]); got != c[1] {
			t.Errorf("%q: %q, quería %q", c[0], got, c[1])
		}
	}
}
