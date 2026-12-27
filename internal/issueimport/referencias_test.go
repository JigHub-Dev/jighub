package issueimport

import (
	"strconv"
	"testing"
)

func TestReferencesBetweenImportedIssuesLinkAgain(t *testing.T) {
	to := func(n int) (string, bool) {
		here, ok := map[int]string{12: "#3", 40: "@41"}[n]
		return here, ok
	}
	for _, c := range []struct{ in, want string }{
		{`Ver \#12 y (\#40), no \#99.`, `Ver #3 y (@41), no \#99.`},
		{`\#12`, `#3`},
		{`otro/repo\#12 y C\#12 y \\#12 y \#12a`, `otro/repo\#12 y C\#12 y \\#12 y \#12a`},
		{"`\\#12` y \\#12\n```\n\\#12\n```\n    \\#12", "`\\#12` y #3\n```\n\\#12\n```\n    \\#12"},
	} {
		if got, _ := RewriteRefs(c.in, to); got != c.want {
			t.Errorf("%q -> %q, quería %q", c.in, got, c.want)
		}
	}
}

func TestAddressesOfImportedIssuesLeadHere(t *testing.T) {
	const u = "https://github.com/acme/app/issues/"
	re := ownURLRE(Origin{IssueURL: func(n int) string { return u + strconv.Itoa(n) }})
	to := func(r issueRef) (string, string, bool) {
		switch {
		case r.number == 12 && r.comment == 0:
			return "#3", "/eq/app/issues/3", true
		case r.number == 12 && r.comment == 77:
			return "#3", "/eq/app/issues/3#c-x", true
		}
		return "", "", false
	}
	const head = "*Importado de [@a](x) en GitHub · [ver el original](" + u + "12#issuecomment-77)*\n\n"
	const foot = "\n\n---\n\n*Importado de [github.com/acme/app#12](" + u + "12), abierto por x.*"
	for _, c := range []struct{ in, want string }{
		{"Ver " + u + "12.", "Ver #3."},
		{"¿Es " + u + "12?", "¿Es #3?"},
		{u + "12?q=1", u + "12?q=1"},
		{"Ver https://GitHub.com/Acme/App/issues/12, (" + u + "12) y <" + u + "12>", "Ver #3, (#3) y #3"},
		{"[como aquí](" + u + "12)", "[como aquí](/eq/app/issues/3)"},
		{"[ref]: " + u + "12", "[ref]: /eq/app/issues/3"},
		{"[" + u + "12](" + u + "12)", "[#3](/eq/app/issues/3)"},
		{u + "12#issuecomment-77", "[#3 (comentario)](/eq/app/issues/3#c-x)"},
		{"[dijo](" + u + "12#issuecomment-77)", "[dijo](/eq/app/issues/3#c-x)"},
		// Las que no son de un issue que entró, o no son solo su dirección, se quedan.
		{u + "99 y " + u + "12#issuecomment-5 y " + u + "123", u + "99 y " + u + "12#issuecomment-5 y " + u + "123"},
		{u + "12#event-4 " + u + "12/x https://web.example/" + u + "12", u + "12#event-4 " + u + "12/x https://web.example/" + u + "12"},
		{"`" + u + "12`\n```\n" + u + "12\n```", "`" + u + "12`\n```\n" + u + "12\n```"},
		{head + "Ver " + u + "12" + foot, head + "Ver #3" + foot},
	} {
		if got, _ := rewriteURLs(c.in, re, to); got != c.want {
			t.Errorf("%q -> %q, quería %q", c.in, got, c.want)
		}
	}
}
