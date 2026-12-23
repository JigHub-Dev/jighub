package community_test

import (
	"testing"

	"jighub/internal/community"
)

func TestCitaConClavesRepetidas(t *testing.T) {
	if _, err := community.ParseCitation([]byte("title: a\ntitle: b\n")); err == nil {
		t.Fatal("tenía que rechazarlo")
	}
}
