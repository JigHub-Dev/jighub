package mcpsrv

import (
	"strings"
	"testing"
)

// read_link lee lo que apunta un enlace con la herramienta que ya lo enseña, y solo de esta instalación.
func TestReadLink(t *testing.T) {
	var seen string
	ctx, s := codeSession(200, `{"path":"a.go","tx":7,"kind":"file","encoding":"utf-8","content":"uno\ndos\ntres\n"}`, &seen)
	s.d.Origin = "https://hub.example.com"
	out, err := s.readLink(ctx, readLinkInput{URL: "https://hub.example.com/o/p/archivo/@7/a.go#L2"})
	if err != nil || !strings.HasPrefix(out, "Leído con read_file (project=o/p)") || !strings.Contains(out, "dos") || !strings.Contains(out, linkDataWarning) {
		t.Errorf("read_link: %q %v", out, err)
	}
	if seen != "GET /api/v1/projects/o/p/file?path=a.go&ref=7" {
		t.Errorf("pidió %q", seen)
	}
	for _, malo := range []string{"https://otro.example.com/o/p/archivo/@7/a.go", "https://hub.example.com/o/p/ajustes", "a.go"} {
		seen = ""
		if _, err := s.readLink(ctx, readLinkInput{URL: malo}); err == nil || seen != "" {
			t.Errorf("%s: %v, pidió %q", malo, err, seen)
		}
	}
}
