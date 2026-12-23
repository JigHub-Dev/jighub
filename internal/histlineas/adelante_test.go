package histlineas

import "testing"

func TestElTramoSeLlevaHaciaDelante(t *testing.T) {
	cases := []struct {
		name, diff     string
		from, to       int
		nfrom, nto     int
		touched, wants bool
	}{
		{"inserción antes", "@@ -0,0 +1,2 @@\n+a\n+b\n", 3, 4, 5, 6, false, true},
		{"borrado antes", "@@ -1,2 +1,0 @@\n-a\n-b\n", 5, 6, 3, 4, false, true},
		{"cambio después", "@@ -9 +9 @@\n-a\n+b\n", 3, 4, 3, 4, false, true},
		{"cambio dentro", "@@ -4 +4,3 @@\n-a\n+b\n+c\n+d\n", 3, 5, 3, 7, true, true},
		{"todo borrado", "@@ -3,3 +2,0 @@\n-a\n-b\n-c\n", 3, 5, 3, 2, true, true},
		{"reemplazo que cubre el principio", "@@ -2,3 +2 @@\n-a\n-b\n-c\n+d\n", 3, 6, 2, 4, true, true},
		{"ilegible", "no es un diff", 1, 2, 0, 0, false, false},
	}
	for _, c := range cases {
		nfrom, nto, touched, ok := Forward(c.diff, c.from, c.to)
		if ok != c.wants || (ok && (nfrom != c.nfrom || nto != c.nto || touched != c.touched)) {
			t.Errorf("%s: %d-%d tocado=%v ok=%v", c.name, nfrom, nto, touched, ok)
		}
	}
}
