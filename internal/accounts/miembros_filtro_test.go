package accounts_test

import (
	"testing"

	"jighub/internal/accounts"
)

func TestFiltrarMiembros(t *testing.T) {
	for what, c := range map[string]struct {
		f    accounts.MemberFilter
		want bool
	}{
		"sin filtro":        {accounts.MemberFilter{}, true},
		"por usuario":       {accounts.MemberFilter{Text: "@AN"}, true},
		"por nombre":        {accounts.MemberFilter{Text: "lópez"}, true},
		"texto que no está": {accounts.MemberFilter{Text: "beto"}, false},
		"otro rol":          {accounts.MemberFilter{Role: "owner"}, false},
		"otro tipo":         {accounts.MemberFilter{Kind: "agent"}, false},
		"todo a la vez":     {accounts.MemberFilter{Text: "an", Role: "reader", Kind: "person"}, true},
	} {
		if got := c.f.Matches("ana", "Ana López", "person", "reader"); got != c.want {
			t.Errorf("%s: %v", what, got)
		}
	}
	for _, f := range []accounts.MemberFilter{{Role: "jefe"}, {Kind: "robot"}} {
		if f.Valid() == nil {
			t.Errorf("%+v tenía que rechazarse", f)
		}
	}
}
