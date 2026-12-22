package histtexto

import (
	"regexp"
	"strings"
	"testing"

	"jighub/internal/histlineas"
)

func TestFoundConExpresion(t *testing.T) {
	q := Query{Text: `ab+c`, Re: regexp.MustCompile(`(?:)ab+c`)}
	if n, at, size := q.found("x abbc abc"); n != 2 || at != 2 || size != 4 {
		t.Errorf("%d %d %d", n, at, size)
	}
	if q.prefix() != "ab" {
		t.Errorf("prefijo %q", q.prefix())
	}
	if n, _, _ := (Query{Text: "abc"}).found("abc abc"); n != 2 {
		t.Errorf("literal: %d", n)
	}
	long := strings.Repeat("y", 2000)
	l := excerpt(histlineas.Row{Kind: '+', Text: long}, 100, 1500)
	if l.At+l.Len > len(l.Text) || l.Match() == "" {
		t.Errorf("trozo: %d %d %d", l.At, l.Len, len(l.Text))
	}
}
