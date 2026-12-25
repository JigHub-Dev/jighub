package boards

import (
	"context"
	"strings"
	"testing"
	"unicode/utf8"

	"jighub/internal/dbtest"
)

// Las minúsculas de la base (boardSQL.low) son las de strings.ToLower en todos los caracteres, sueltos y mezclados.
func TestLowerEnSQLComoEnGo(t *testing.T) {
	pool := dbtest.Pool(t)
	var in []string
	for r := rune(1); r <= utf8.MaxRune; r++ {
		if utf8.ValidRune(r) {
			in = append(in, string(r))
		}
	}
	// Con caracteres de los dos tramos de la tabla en el mismo texto, y sin ninguno fuera de ASCII.
	in = append(in, "", "ABC xyz 100% a_b", "ÁRBOL Ñandú", "ÁRBOL ĞΣ 𐐀 İstanbul K", "straße ẞ ǅ Ⅻ Ⓐ Ａ 🎉")
	b := &boardSQL{}
	x := b.low("t.x")
	b.args = append(b.args, in)
	rows, err := pool.Query(context.Background(), "SELECT t.x, "+x+" FROM unnest($7::text[]) t(x)", b.args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	n, bad := 0, 0
	for rows.Next() {
		var s, low string
		if err := rows.Scan(&s, &low); err != nil {
			t.Fatal(err)
		}
		n++
		if want := strings.ToLower(s); low != want {
			if bad++; bad <= 10 {
				t.Errorf("%+q: la base dice %+q y Go %+q", s, low, want)
			}
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if n != len(in) || bad > 0 {
		t.Fatalf("%d de %d textos, %d distintos", n, len(in), bad)
	}
}
