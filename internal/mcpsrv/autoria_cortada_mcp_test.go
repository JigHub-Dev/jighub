package mcpsrv

import (
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
)

// Una autoría que no cabe dice con qué lines seguir.
func TestLineAuthorsCortadoDiceComoSeguir(t *testing.T) {
	ctx, s := apiSession(func(w http.ResponseWriter, _ *http.Request) {
		var rows []string
		for i := 1; i <= 800; i++ {
			n := strconv.Itoa(i)
			rows = append(rows, `{"from":`+n+`,"to":`+n+`,"tx":`+n+`,"agent":"a","motive":"`+strings.Repeat("m", 150)+`"}`)
		}
		_, _ = io.WriteString(w, `{"tx":900,"lines":800,"ranges":[`+strings.Join(rows, ",")+`]}`)
	})
	got, err := s.lineAuthors(ctx, lineAuthorsInput{Project: "a/b", Path: "a.go"})
	if err != nil || !strings.Contains(got, `-800" y change=900.`) {
		t.Fatalf("autoría cortada: %v %s", err, got[max(0, len(got)-200):])
	}
}
