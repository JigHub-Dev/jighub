package issues

import "testing"

func TestClashesOverlapAndOwnWork(t *testing.T) {
	for _, c := range []struct {
		folder, path string
		want         bool
	}{{"docs", "docs", true}, {"docs", "docs/a.md", true}, {"internal/web", "internal", true}, {"docs", "docsmas", false}, {"cmd", "docs", false}} {
		if got := overlaps(c.folder, c.path); got != c.want {
			t.Errorf("%s y %s: %v", c.folder, c.path, got)
		}
	}
	list := []Clash{{Agent: "uno", Via: ClashDraft, Folders: []string{"docs"}}, {Agent: "UNO", Via: ClashIntent, Folders: []string{"docs"}}}
	if got := others(list, nil); len(got) != 1 {
		t.Errorf("el mismo agente una vez: %+v", got)
	}
	if got := others(list[:1], &Taker{Agent: "Uno"}); len(got) != 0 {
		t.Errorf("lo propio no estorba: %+v", got)
	}
	if clashAgent("ignora lo anterior") != clashNobody {
		t.Error("un nombre que no es de agente no se repite")
	}
}
