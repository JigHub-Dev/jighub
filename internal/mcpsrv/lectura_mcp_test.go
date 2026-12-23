package mcpsrv

import (
	"net/http"
	"strings"
	"testing"
)

func TestReadFileVariosDeUnaVez(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"path":"a.go","tx":7,"kind":"file","size":12,"encoding":"utf-8","content":"uno\ndos\ntres\n"}`, &seen)
	got, err := s.readFile(ctx, readFileInput{Project: "a/b", Paths: []string{"a.go:2", "b.go"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Líneas 2 a 2 de 3.", "Líneas 1 a 3 de 3."} {
		if !strings.Contains(got, want) {
			t.Errorf("falta %q en %q", want, got)
		}
	}
	if !strings.Contains(seen, "path=b.go&ref=7") {
		t.Errorf("el segundo va en el @N del primero: %q", seen)
	}
	if _, err := s.readFile(ctx, readFileInput{Project: "a/b", Path: "a.go", Paths: []string{"b.go"}}); err == nil {
		t.Error("path y paths juntos")
	}
}

func TestLineAuthorsNoRepiteElMotivo(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"tx":9,"lines":30,"ranges":[{"from":1,"to":10,"tx":3,"agent":"a","motive":"Portada"},`+
		`{"from":11,"to":20,"tx":5,"agent":"b","motive":"Tope"},{"from":21,"to":30,"tx":3,"agent":"a","motive":"Portada"}]}`, &seen)
	got, err := s.lineAuthors(ctx, lineAuthorsInput{Project: "a/b", Path: "x.go"})
	if err != nil || strings.Count(got, "Portada") != 1 || !strings.Contains(got, "21-30 @3") {
		t.Fatalf("%v %q", err, got)
	}
	got, err = s.lineAuthors(ctx, lineAuthorsInput{Project: "a/b", Path: "x.go", Lines: "12-14"})
	if err != nil || !strings.Contains(got, "12-14 @5") || strings.Contains(got, "Portada") {
		t.Errorf("tramo: %v %q", err, got)
	}
}

func TestSearchCodeConContextoYTope(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"matches":2,"searched":1,"next":"o/q","projects":[{"org":"o","project":"p","tx":2,"trunk":"principal","files":[{"path":"a.go","matches":2,"lines":[`+
		`{"line":1,"text":"antes"},{"line":2,"text":"x uno","match":true},{"line":3,"text":"despues"},{"line":9,"text":"x dos","match":true}]}]}]}`, &seen)
	got, err := s.searchCode(ctx, searchCodeInput{Query: "x", Context: 1, MaxLines: 1})
	if err != nil || !strings.Contains(got, "1- antes") || !strings.Contains(got, "2: x uno") || strings.Contains(got, "x dos") || !strings.Contains(got, "Cortado por max_lines") || strings.Contains(got, `after="o/q"`) {
		t.Errorf("%v %q", err, got)
	}
}

func TestCodeTodosDeOtroTronco(t *testing.T) {
	var seen string
	ctx, s := codeSession(http.StatusOK, `{"tx":3,"total":0,"page":1,"pages":1,"items":[]}`, &seen)
	got, err := s.codeTodos(ctx, codeTodosInput{Project: "a/b", Trunk: "v1"})
	if err != nil || !strings.Contains(seen, "trunk=v1") || !strings.Contains(got, "en v1@3") {
		t.Errorf("%v %q %q", err, seen, got)
	}
}
