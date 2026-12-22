package diseno

import (
	"strings"
	"testing"
)

func TestAvisaDeLoQueNoSeCarga(t *testing.T) {
	for css, want := range map[string]string{
		`a{background:u\72l(https://o.example/a.png)}`:                                    "url() con",
		`a{background:\75 rl("https://o.example/a.png")}`:                                 "url() con",
		`a{background:url(https\3a //o.example/a.png)}`:                                   "url() con",
		`a{background:url("https://o.example/a\"b.png")}`:                                 "url() con",
		`a{background-image:image-set("https://o.example/a.png" 1x)}`:                     "image-set()",
		`a{background-image:-webkit-image-set(url(a) 1x, 'b.png' 2x)}`:                    "image-set()",
		`a{background-image:image-set(url("https://o.example/a.png") 1x)}`:                "",
		`a{background-image:image-set(url("https://o.example/a.png") type("image/png"))}`: "",
		`a::before{content:"\201C"} a{background:url("https://o.example/a(1).png")}`:      "",
	} {
		c := &cleaner{}
		c.unloadable(css)
		got := strings.Join(c.page.Removed, " | ")
		if (want == "" && got != "") || !strings.Contains(got, want) {
			t.Errorf("%s → %q, se esperaba %q", css, got, want)
		}
	}
}
