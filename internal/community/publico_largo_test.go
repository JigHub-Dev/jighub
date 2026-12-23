package community_test

import (
	"net/url"
	"strings"
	"testing"

	"jighub/internal/community"
)

// Lo que se busca en Explorar tiene un largo máximo, contado en letras.
func TestBusquedaDeExplorarConTope(t *testing.T) {
	q := community.ParseExploreQuery(url.Values{"q": {strings.Repeat("ñ", 5000)}})
	if n := len([]rune(q.Text)); n != 200 {
		t.Fatalf("largo: %d", n)
	}
}
