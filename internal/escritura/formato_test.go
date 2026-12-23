package escritura

import "testing"

// La lista conserva comentarios y lo demás; solo entra o sale la línea del cambio pedido.
func TestMarkList(t *testing.T) {
	const antes = "# formato\n@3\n12   # prettier\n"
	for _, c := range []struct {
		data   string
		tx     uint64
		on     bool
		quiero string
		cambia bool
	}{
		{antes, 20, true, antes + "@20\n", true},
		{"@3", 4, true, "@3\n@4\n", true},
		{"", 4, true, "@4\n", true},
		{antes, 12, false, "# formato\n@3\n", true},
		{antes, 3, true, antes, false},
		{antes, 7, false, antes, false},
		{"# @7\n", 7, false, "# @7\n", false},
	} {
		got, changed := markList([]byte(c.data), c.tx, c.on)
		if string(got) != c.quiero || changed != c.cambia {
			t.Errorf("markList(%q, %d, %t) = %q %t", c.data, c.tx, c.on, got, changed)
		}
	}
}
