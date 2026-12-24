package web

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// Cada salto de línea cuenta uno, como en el maxlength del navegador, que manda CR LF.
func TestFormTextSaltos(t *testing.T) {
	body := url.Values{"texto": {"uno\r\ndos\r\ntres"}}.Encode()
	r, err := http.NewRequest(http.MethodPost, "/x", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if got := formText(r, "texto"); got != "uno\ndos\ntres" {
		t.Errorf("formText = %q", got)
	}
}
