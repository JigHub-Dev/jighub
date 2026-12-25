package codesearch

import (
	"context"
	"testing"

	"jighub/internal/jigd"
)

type autoriaTrabada struct{ calls int }

func (a *autoriaTrabada) Tree(context.Context, string, uint64, string) (jigd.Tree, error) {
	return jigd.Tree{}, nil
}

func (a *autoriaTrabada) LogQuery(context.Context, string, jigd.LogQuery) (jigd.LogPage, error) {
	a.calls++
	next := uint64(9)
	return jigd.LogPage{More: true, NextBefore: &next}, nil
}

// Un log que no avanza deja de pedirse y lo no comprobado se cuenta.
func TestByAuthorInTrunkSinAvance(t *testing.T) {
	a := &autoriaTrabada{}
	_, unknown, err := ByAuthorInTrunk(context.Background(), a, "p", 9, Filters{Agent: "ana"}, []File{{Path: "a", LastTx: 3}})
	if err != nil || unknown != 1 || a.calls > 2 {
		t.Errorf("%d llamadas, %d sin comprobar, %v", a.calls, unknown, err)
	}
}
