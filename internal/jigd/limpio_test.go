package jigd

import (
	"strings"
	"testing"
)

func TestDecodedTextsAreClean(t *testing.T) {
	var page LogResult
	raw := []byte(`{"tip":1,"records":[{"tx":1,"agent":"a\u0000","model":"m\u0000","human":"h\u0000","motive":"x\u0000y","task":"t\u0000","folder":"f\u0000","kind":{"type":"land"}}]}`)
	if err := unmarshalResult(raw, &page); err != nil {
		t.Fatal(err)
	}
	r := page.Records[0]
	for _, v := range []string{r.Agent, *r.Model, *r.Human, r.Motive, r.Task, r.Folder} {
		if strings.ContainsRune(v, 0) || !strings.Contains(v, nulSubstitute) {
			t.Errorf("%q", v)
		}
	}

	var show Show
	raw = []byte(`{"tx":1,"agent_says":{"motive":"a\u0000","notes":{"text":"n\u0000"}},"changes":[{"path":"p\u0000","op":"add"}],"post_notes":[{"text":"q\u0000","raw":"\\u0000"}]}`)
	if err := unmarshalResult(raw, &show); err != nil {
		t.Fatal(err)
	}
	if show.AgentSays.Motive != "a"+nulSubstitute || show.AgentSays.Notes.Text != "n"+nulSubstitute || show.Changes[0].Path != "p"+nulSubstitute {
		t.Errorf("show: %+v %+v %+v", show.AgentSays, show.AgentSays.Notes, show.Changes)
	}
	if got := string(show.PostNotes[0]); got != `{"text":"q\ufffd","raw":"\\u0000"}` {
		t.Errorf("json: %s", got)
	}

	var file catChunk
	if err := unmarshalResult([]byte(`{"content":"a\u0000b"}`), &file); err != nil {
		t.Fatal(err)
	}
	if file.Content != "a\x00b" {
		t.Errorf("contenido: %q", file.Content)
	}
}
