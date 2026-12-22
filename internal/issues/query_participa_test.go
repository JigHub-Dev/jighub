package issues

import "testing"

func TestBuscarSinEtiquetaYPorQuienParticipa(t *testing.T) {
	q := ParseQuery(`is:open -label:"no se hará" commenter:@ana involves:me`)
	if len(q.NotLabels) != 1 || q.NotLabels[0] != "no se hará" || q.Commenter != "ana" || q.Involves != "me" || len(q.Labels) != 0 || q.Text != "" {
		t.Fatalf("%+v", q)
	}
	if !q.UsesMe() || q.Resolve("luis").Involves != "luis" {
		t.Error("`me` no se cambia por quien mira")
	}
	if got := ParseQuery(q.String()).String(); got != q.String() {
		t.Errorf("no vuelve igual: %q != %q", got, q.String())
	}
}
