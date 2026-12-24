package terminal

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestIssueVerDiceAdondeSeMovio(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"number":10,"title":"Issue transferido a otro proyecto","state":"closed","state_reason":"not_planned",`+
			`"moved_to":{"project":"q","number":1,"url":"https://x/o/q/issues/1"}}`)
	}))
	defer srv.Close()
	if code, out, errs := correr(conSesion(t, srv.URL), "issue", "ver", "o/p", "10"); code != salidaBien || !strings.Contains(out, "Se movió a q#1") {
		t.Errorf("%d %q %q", code, out, errs)
	}
}
