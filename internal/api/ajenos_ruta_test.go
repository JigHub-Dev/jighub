package api

import (
	"reflect"
	"strconv"
	"testing"
)

func TestOtherWorkJuntaYAcota(t *testing.T) {
	o := otherWork{index: map[string]int{}}
	o.add("a", otherWorkJSON{Kind: otherDraft, Agent: "uno"}, "x.go")
	o.add("a", otherWorkJSON{Kind: otherDraft, Agent: "uno"}, "x.go", "y.go")
	if len(o.list) != 1 || !reflect.DeepEqual(o.list[0].Paths, []string{"x.go", "y.go"}) {
		t.Fatalf("juntar: %+v", o.list)
	}
	for i := range maxOthers * 2 {
		o.add(strconv.Itoa(i), otherWorkJSON{Kind: otherIntent}, "x.go")
	}
	if len(o.list) != maxOthers {
		t.Errorf("tope: %d", len(o.list))
	}
}
