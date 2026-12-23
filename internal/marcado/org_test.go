package marcado

import (
	"strings"
	"testing"
)

func TestFromOrg(t *testing.T) {
	out := string(FromOrg([]byte(`#+TITLE: Guía
#+OPTIONS: toc:nil
* Uno /dos/
:PROPERTIES:
:ID: 1
:END:
Texto *fuerte*, =código= y [[https://example.org][enlace]].
- [X] hecho
- [ ] falta
#+BEGIN_SRC go
x := 1 // **no**
#+END_SRC
| a | b |
|---+---|
| 1 | 2 |
: fijo
# comentario
`)))
	for _, want := range []string{"# Guía\n", "# Uno *dos*\n", "Texto **fuerte**, `código` y [enlace](<https://example.org>).\n", "- [x] hecho\n- [ ] falta\n", "```go\nx := 1 // **no**\n```\n", "| a | b |\n|---|---|\n| 1 | 2 |\n", "```\nfijo\n```\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("falta %q en\n%s", want, out)
		}
	}
	for _, no := range []string{"OPTIONS", ":ID:", "comentario"} {
		if strings.Contains(out, no) {
			t.Errorf("sobra %q en\n%s", no, out)
		}
	}
}

func TestFromOrgHostil(t *testing.T) {
	for _, s := range []string{strings.Repeat("#+begin_quote\n", 5000), strings.Repeat("*a ", 20_000), strings.Repeat("[[", 20_000), "| " + strings.Repeat("x|", 100_000), strings.Repeat(":a:\n", 20_000)} {
		if out := FromOrg([]byte(s)); len(out) > 8*len(s)+1024 {
			t.Errorf("%.20q crece a %d", s, len(out))
		}
	}
	if out := string(FromOrg([]byte("<script>alert(1)</script>"))); strings.Contains(out, "<script") && !strings.Contains(out, `\<script`) {
		t.Error(out)
	}
}
