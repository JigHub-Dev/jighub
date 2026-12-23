package escritura

import (
	"slices"
	"strings"
	"testing"
)

func TestProposalSecrets(t *testing.T) {
	const key = "AKIA" + "IOSFODNN7EXAMPLE"
	w := func(p, c string) Change { return Change{Path: p, Content: []byte(c)} }

	no := ProposalSecrets([]Change{w("a.go", "x\nclave = "+key+"\n"), w("secrets.json", "{}"), {Path: "id_rsa", Delete: true}, w(".env", "A=1")}, "", nil)
	if no == nil || no.Code != "possible_secret" || !slices.Equal(no.Paths, []string{"a.go", "secrets.json"}) {
		t.Fatalf("archivos: %+v", no)
	}
	if !strings.Contains(no.Msg, "a.go, línea 2") || strings.Contains(no.Msg, key) {
		t.Fatalf("mensaje: %s", no.Msg)
	}
	if no := ProposalSecrets([]Change{w("a.go", key)}, "", []string{"a.go"}); no != nil {
		t.Fatalf("confirmado: %+v", no)
	}

	patch := "--- a/a.go\n+++ b/a.go\n@@ -10,2 +10,4 @@\n uno\n+dos\n+clave = " + key + "\n tres\n"
	no = ProposalSecrets(nil, patch, nil)
	if no == nil || !slices.Equal(no.Paths, []string{"a.go"}) || !strings.Contains(no.Msg, "a.go, línea 12") {
		t.Fatalf("parche: %+v", no)
	}
	// Lo que el parche quita o ya estaba no frena.
	gone := "--- a/a.go\n+++ b/a.go\n@@ -1,2 +1,2 @@\n " + key + "\n-" + key + "\n+limpio\n"
	if no := ProposalSecrets(nil, gone, nil); no != nil {
		t.Fatalf("solo quita: %+v", no)
	}
}
