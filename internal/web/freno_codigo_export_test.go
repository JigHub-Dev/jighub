package web

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
)

// CodePagesSinRuta son los patrones de codePages que ningún mux del servidor atiende.
func (s *Server) CodePagesSinRuta() []string {
	param := regexp.MustCompile(`\{[^}]+\}`)
	var out []string
	for pattern := range codePages {
		method, path, _ := strings.Cut(pattern, " ")
		r := httptest.NewRequest(method, param.ReplaceAllString(path, "x"), nil)
		served := false
		for _, mux := range []*http.ServeMux{s.global, s.projects} {
			if _, got := mux.Handler(r); got == pattern {
				served = true
			}
		}
		if !served {
			out = append(out, pattern)
		}
	}
	return out
}
