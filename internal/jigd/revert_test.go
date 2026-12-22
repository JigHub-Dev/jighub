package jigd

import (
	"encoding/json"
	"testing"
)

// jig dice de dónde viene un renombre en `from`; jighub lo lee como OldPath y lo sigue entregando como `old_path`.
func TestDiffLeeElOrigenDeUnRenombre(t *testing.T) {
	var d Diff
	if err := json.Unmarshal([]byte(`{"files":[{"path":"b","op":"rename","from":"a","similarity":100}]}`), &d); err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 1 || d.Files[0].OldPath != "a" || d.Files[0].Path != "b" {
		t.Fatalf("%+v", d.Files)
	}
}
