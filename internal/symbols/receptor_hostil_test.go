package symbols

import "testing"

func TestReceiverAtInvalidUTF8(t *testing.T) {
	ReceiverAt(Python, []byte("se\xf1or = X()\nse\xf1or.saluda()\n"), 2, "saluda")
}

func FuzzReceiverAt(f *testing.F) {
	f.Add("x = new T()\nx.m()", 2, "m", uint8(0))
	f.Add("se\xf1or::m(); this.m", 1, "m", uint8(1))
	langs := []string{Go, Python, Ruby, Rust, Java, CSharp, Cpp, PHP, JavaScript, TypeScript, Swift}
	f.Fuzz(func(t *testing.T, src string, line int, name string, lang uint8) {
		if len(src) > 64<<10 {
			return
		}
		ReceiverAt(langs[int(lang)%len(langs)], []byte(src), line, name)
	})
}
