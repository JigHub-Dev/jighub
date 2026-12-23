package webhooks

import (
	"slices"
	"testing"
)

func TestCleanTrunks(t *testing.T) {
	got, err := CleanTrunks([]string{" Principal ", "v*", "", "v*", "release/*"})
	if err != nil || !slices.Equal(got, []string{"principal", "v*", "release/*"}) {
		t.Fatalf("CleanTrunks = %q, %v", got, err)
	}
	for _, bad := range [][]string{{"/v1"}, {"v 1"}, {"v[1"}, {"-x"}, {"a", "b", "c", "d", "e", "f", "g", "h", "i", "j", "k"}} {
		if _, err := CleanTrunks(bad); err != ErrTrunks {
			t.Errorf("CleanTrunks(%q) = %v, se esperaba ErrTrunks", bad, err)
		}
	}
}

func TestTrunksMatch(t *testing.T) {
	for _, c := range []struct {
		filter []string
		typ    string
		data   string
		want   bool
	}{
		{nil, TrunkRed, `{"trunk":"v1"}`, true},
		{[]string{"principal"}, LandCreated, `{"tx":3}`, true},
		{[]string{"principal"}, TrunkRed, `{"trunk":"v1"}`, false},
		{[]string{"v*"}, TrunkRed, `{"trunk":"v1"}`, true},
		{[]string{"v*"}, VerifyRed, `{}`, false},
		{[]string{"v1"}, Revert, `{"trunk":"v1"}`, true},
		{[]string{"v1"}, TrunkCreated, `{"name":"v2"}`, false},
		{[]string{"v1"}, FreezeCreated, `{"trunk":""}`, true},
		{[]string{"v1"}, FreezeCreated, `{"trunk":"v2"}`, false},
		{[]string{"v1"}, IssueOpened, `{"number":1}`, true},
		{[]string{"release/*"}, TrunkLand, `{"trunk":"release/1.x"}`, true},
	} {
		if got := TrunksMatch(c.filter, c.typ, []byte(`{"data":`+c.data+`}`)); got != c.want {
			t.Errorf("TrunksMatch(%q, %s, %s) = %v", c.filter, c.typ, c.data, got)
		}
	}
}
