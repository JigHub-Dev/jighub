package porhacer

import (
	"context"
	"errors"
	"strings"
	"testing"

	"jighub/internal/codesearch"
	"jighub/internal/codesearch/fakejigd"
	"jighub/internal/jigd"
)

func TestMatcherYMarcas(t *testing.T) {
	if _, ok := Matcher("XXX"); ok {
		t.Error("solo TODO y FIXME")
	}
	m, ok := Matcher("")
	if !ok {
		t.Fatal("no compila")
	}
	src := "a()\n\t// TODO(ana): arreglar\nTODOS = 1\n# todo\n/* FIXME " + strings.Repeat("x", 300) + " */\n"
	fj := fakejigd.New(t, fakejigd.Repo{Project: "jig", Versions: []fakejigd.Version{{Files: map[string]string{"d/a.go": src}}}})
	res, err := codesearch.Search(context.Background(), codesearch.Request{Files: []codesearch.File{{Path: "d/a.go"}}, Matcher: m,
		Engine: codesearch.EngineFor(fj.Client, "jig", 1, "", 1)})
	if err != nil {
		t.Fatal(err)
	}
	marks, more := Collect(res)
	if more || len(marks) != 2 {
		t.Fatalf("marcas: %+v", marks)
	}
	if got := marks[0]; got.Line != 2 || got.Tag != "TODO" || got.Owner != "ana" || got.Text != "// TODO(ana): arreglar" {
		t.Errorf("primera: %+v", got)
	}
	if got := marks[1]; got.Line != 5 || got.Tag != "FIXME" || !strings.HasSuffix(got.Text, "…") {
		t.Errorf("segunda: %+v", got)
	}
}

func TestInDir(t *testing.T) {
	files := []codesearch.File{{Path: "a/x.go"}, {Path: "ab/x.go"}, {Path: "a"}}
	if got := InDir(files, "a"); len(got) != 2 || got[0].Path != "a/x.go" {
		t.Errorf("%+v", got)
	}
}

func TestSign(t *testing.T) {
	tx, human := uint64(7), "ana"
	marks := []Mark{{Path: "a.go", Line: 2}, {Path: "a.go", Line: 9}, {Path: "no.go", Line: 1}}
	asked := 0
	partial := Sign(context.Background(), marks, 9, func(_ context.Context, path string, _ uint64) (jigd.BlameResult, error) {
		asked++
		if path == "no.go" {
			return jigd.BlameResult{}, errors.New("no")
		}
		return jigd.BlameResult{Ranges: []jigd.BlameRange{{From: 1, To: 3, Tx: &tx, Agent: "bot", Human: &human}}}, nil
	})
	if !partial || asked != 2 {
		t.Errorf("sin firmar: %v; pedidas: %d", partial, asked)
	}
	if marks[0].Tx != 7 || marks[0].Agent != "bot" || marks[0].Human != "ana" || marks[1].Tx != 0 || marks[2].Tx != 0 {
		t.Errorf("%+v", marks)
	}
}
