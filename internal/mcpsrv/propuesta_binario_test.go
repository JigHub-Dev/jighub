package mcpsrv

import (
	"context"
	"strings"
	"testing"
)

// Un binario viaja en una propuesta, como al subirlo desde la web.
func TestProponerConBinario(t *testing.T) {
	var seen []string
	s := restoSession(`{"number":3,"version":1,"files":1,"state":"open"}`, &seen)
	in := proposeInput{Project: "a/b", Title: "Logo", BaseTx: 4, Files: []fileInput{{Path: "logo.png", ContentBase64: "AAE="}}}
	if _, err := s.proposeChange(context.Background(), in); err != nil {
		t.Fatal(err)
	}
	if len(seen) == 0 || !strings.Contains(seen[0], `"content_base64":"AAE="`) {
		t.Errorf("pidió %v", seen)
	}
}
