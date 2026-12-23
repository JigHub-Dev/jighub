package usos

import (
	"slices"
	"testing"

	"jighub/internal/symbols"
)

func TestRuby(t *testing.T) {
	lib := []manifest{{Path: "acme-text.gemspec", Src: "Gem::Specification.new do |s|\n  s.name = \"acme-text\"\nend\n"}}
	dep := rubyDecls([]manifest{{Path: "Gemfile", Src: "source 'x'\ngem \"acme-text\", \"~> 1\"\n"}})
	class := &Origin{Name: "Parser", Path: "lib/acme/text/parser.rb", Family: famRuby, Kind: symbols.KindClass, scope: "Acme.Text"}
	method := &Origin{Name: "parse", Path: class.Path, Family: famRuby, Kind: symbols.KindMethod, scope: "Acme.Text.Parser", Member: true}
	for _, o := range []*Origin{class, method} {
		if note := rubyOrigin(o, lib, ""); note != "" {
			t.Fatal(note)
		}
	}
	f, ok := rubyUses(class, dep, "app/a.rb", "x = Acme::Text::Parser.new\n")
	want(t, "módulo con el nombre de la gema", f, ok, Sure)
	f, ok = rubyUses(class, nil, "app/a.rb", "require 'acme/text'\nx = ::Acme::Text::Parser.new\n")
	want(t, "sin Gemfile", f, ok, Maybe)
	f, ok = rubyUses(class, dep, "app/a.rb", "# Acme::Text::Parser\ny = 'Acme::Text::Parser'\nOtro::Parser.new\n")
	want(t, "comentario, cadena y otro módulo", f, ok, "")
	f, ok = rubyUses(method, dep, "app/a.rb", "Acme::Text::Parser.parse('x')\n")
	want(t, "método de módulo", f, ok, Sure)
	f, ok = rubyUses(method, dep, "app/a.rb", "require \"acme-text\"\nobjeto.parse('x')\n")
	want(t, "sobre un objeto", f, ok, Maybe)

	out := &Origin{Name: "X", Path: "app/x.rb", Family: famRuby}
	if rubyOrigin(out, lib, "") == "" {
		t.Error("fuera de lib/ no se publica")
	}
	got := External("a.rb", "require 'acme/text'\nAcme::Text.parse('x')\n")
	if !slices.Contains(got, "Text") || !slices.Contains(got, "parse") {
		t.Errorf("de fuera: %v", got)
	}
}
