package espera

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCierre(t *testing.T) {
	for _, c := range []struct {
		issue, hecho, imposible, falta string
	}{
		{`{"number":1,"state":"closed","state_reason":"resolved","closed_by_tx":9}`, "@9", "", ""},
		{`{"number":1,"state":"closed","state_reason":"not_planned"}`, "", "sin hacerse", ""},
		{`{"number":1,"state":"closed","state_reason":"duplicate","duplicate_of":4}`, "", "#4", ""},
		{`{"number":1,"state":"closed","moved_to":{"project":"otro","number":7}}`, "", "otro#7", ""},
		{`{"number":1,"state":"open","lands":[{"tx":5,"waits_green":true}]}`, "", "", "@5"},
		{`{"number":1,"state":"open","queue":{"exhausted":true}}`, "", "intentos", ""},
		{`{"number":1,"state":"open","queue":{"agent":"bot"}}`, "", "", "lo tiene"},
		{`{"number":1,"state":"open","blocked":true}`, "", "", "bloquea"},
		{`{"number":1,"state":"open"}`, "", "", "que se cierre #1"},
	} {
		var x UnIssue
		if err := json.Unmarshal([]byte(c.issue), &x); err != nil {
			t.Fatal(err)
		}
		r := Cierre(x)
		for _, got := range [][2]string{{r.Hecho, c.hecho}, {r.Imposible, c.imposible}, {r.Falta, c.falta}} {
			if (got[1] == "") != (got[0] == "") || !strings.Contains(got[0], got[1]) {
				t.Errorf("%s: %+v", c.issue, r)
				break
			}
		}
	}
}
