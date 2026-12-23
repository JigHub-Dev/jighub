package mcpsrv

import (
	"context"
	"testing"
)

// web_link compone la dirección sin pedir nada a la API.
func TestWebLink(t *testing.T) {
	s := &session{d: Deps{Origin: "https://hub.example.com"}}
	got, err := s.webLink(context.Background(), webLinkInput{Project: "o/p", What: "propuesta 4"})
	if err != nil || got != "https://hub.example.com/o/p/propuestas/4" {
		t.Errorf("%q %v", got, err)
	}
	if got, err := s.webLink(context.Background(), webLinkInput{Project: "o", What: "@3"}); err == nil {
		t.Errorf("sin proyecto: %q", got)
	}
}
