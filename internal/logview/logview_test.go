package logview

import (
	"strings"
	"testing"
)

func TestSelect(t *testing.T) {
	log := "uno\ndos\nError: tres\ncuatro\ncinco\nFAIL seis\nsiete\n"
	for _, c := range []struct {
		q    Query
		want string
		next int
	}{
		{Query{}, "1: uno\n2: dos\n3: Error: tres\n4: cuatro\n5: cinco\n6: FAIL seis\n7: siete\n", 0},
		{Query{MaxLines: 2}, "6: FAIL seis\n7: siete\n", 0},
		{Query{From: 2, MaxLines: 2}, "2: dos\n3: Error: tres\n", 4},
		{Query{From: 7}, "7: siete\n", 0},
		{Query{From: 9}, "", 0},
		{Query{Search: "error|fail"}, "3: Error: tres\n…\n6: FAIL seis\n", 0},
		{Query{Search: "error|fail", Context: 1}, "2: dos\n3: Error: tres\n4: cuatro\n5: cinco\n6: FAIL seis\n7: siete\n", 0},
		{Query{Search: "error|fail", MaxLines: 1}, "3: Error: tres\n", 6},
		{Query{Search: "error|fail", From: 4}, "6: FAIL seis\n", 0},
	} {
		v := Select(log, c.q)
		if got := v.Numbered(); got != c.want || v.Next != c.next || v.Total != 7 {
			t.Errorf("%+v: %q next %d total %d", c.q, got, v.Next, v.Total)
		}
	}
	if v := Select(log, Query{Search: "error|fail", MaxLines: 1}); v.Matches != 2 {
		t.Errorf("hallazgos: %d", v.Matches)
	}
	if v := Select("", Query{}); v.Total != 0 || v.Numbered() != "" {
		t.Errorf("vacío: %+v", v)
	}
	if v := Select(strings.Repeat("ñ", MaxLine), Query{MaxBytes: 10}); len(v.Lines) != 1 || !strings.HasSuffix(v.Lines[0].Text, " […]") {
		t.Errorf("línea larga: %+v", v.Lines)
	}
}

func TestFresh(t *testing.T) {
	if got := Fresh("a\n", "a\nb\n"); got != "b\n" {
		t.Errorf("crece: %q", got)
	}
	long := strings.Repeat("x", 300) + "final visto\n"
	if got := Fresh("principio\n"+long, "principio\n[…]\n"+long+"nuevo\n"); got != "nuevo\n" {
		t.Errorf("recortado: %q", got)
	}
	if got := Fresh("otra cosa", "nuevo"); got != "nuevo" {
		t.Errorf("sin relación: %q", got)
	}
}
