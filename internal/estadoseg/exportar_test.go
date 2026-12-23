package estadoseg

import (
	"strings"
	"testing"
)

func TestCSVNoEscribeCerosDeLoQueNoSeVe(t *testing.T) {
	var b strings.Builder
	err := WriteCSV(&b, []ProjectSecurity{
		{Project: "=a/b", Policy: &SecurityPolicyFile{}},
		{Project: "a/c", Detail: true, Dependencies: &SecurityCounts{Total: 2, High: 2}, Checked: new(bool),
			Secrets: &SecuritySecrets{Held: 1, Detecting: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(b.String()), "\n")
	want := []string{"'=a/b,false,,,,,,,,,,,,,,,,,,false,,", "a/c,true,2,0,2,0,0,0,false,,,,,,,,0,1,true,,,"}
	if len(lines) != 3 || lines[1] != want[0] || lines[2] != want[1] {
		t.Errorf("%q", lines)
	}
}
