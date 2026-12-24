package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"jighub/internal/issues"
	"jighub/internal/proposals"
)

// Issues y propuestas comparten numeración: al no encontrar uno se dice dónde más mirar ese número.
func TestNumeroQueNoExisteCuentaLaNumeracionCompartida(t *testing.T) {
	a := &API{}
	for quiere, falla := range map[string]func(w http.ResponseWriter){
		"jh propuesta ver": func(w http.ResponseWriter) { a.failIssue(w, issues.ErrNotFound) },
		"jh issue ver":     func(w http.ResponseWriter) { a.failProp(w, proposals.ErrNotFound) },
	} {
		w := httptest.NewRecorder()
		falla(w)
		if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), quiere) {
			t.Errorf("falta %q: %d %s", quiere, w.Code, w.Body)
		}
	}
}
