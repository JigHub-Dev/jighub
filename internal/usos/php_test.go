package usos

import (
	"slices"
	"testing"

	"jighub/internal/symbols"
)

func TestPHP(t *testing.T) {
	lib := []manifest{{Path: "composer.json", Src: `{"name":"acme/text","require":[]}`}}
	dep := phpPackages([]manifest{{Path: "composer.json", Src: `{"name":"acme/app","require":{"acme/text":"^1"}}`}})
	const def = "<?php\nnamespace Acme\\Text;\n\nclass Parser\n{\n    public static function parse($s) {}\n}\n"
	class := &Origin{Name: "Parser", Path: "src/Parser.php", Family: famPHP, Kind: symbols.KindClass, sig: "class Parser"}
	method := &Origin{Name: "parse", Path: class.Path, Family: famPHP, Kind: symbols.KindMethod, scope: "Parser", sig: "public static function parse($s) {}", Member: true}
	for _, o := range []*Origin{class, method} {
		if note := phpOrigin(o, lib, def); note != "" {
			t.Fatal(note)
		}
	}
	if class.Dist != "acme/text" || class.Exact[0] != `Acme\Text\Parser` || method.Exact[0] != `Acme\Text\Parser::parse` {
		t.Fatalf("%q %v %v", class.Dist, class.Exact, method.Exact)
	}
	f, ok := phpFileUses(class, dep, "a.php", "<?php\nuse Acme\\Text\\Parser as P;\n$x = new P();\n")
	want(t, "alias", f, ok, Sure)
	f, ok = phpFileUses(class, dep, "a.php", "<?php\nuse Acme\\Text\\{Parser, Otro};\n$x = new Parser();\n")
	want(t, "agrupado", f, ok, Sure)
	f, ok = phpFileUses(class, nil, "a.php", "<?php\n$x = new \\Acme\\Text\\Parser();\n")
	want(t, "sin composer", f, ok, Maybe)
	f, ok = phpFileUses(class, dep, "a.php", "<?php\nuse Otro\\Parser;\n// use Acme\\Text\\Parser;\n$x = new Parser('Acme\\Text\\Parser');\n")
	want(t, "otro Parser", f, ok, "")
	f, ok = phpFileUses(method, dep, "a.php", "<?php\nuse Acme\\Text\\Parser;\n$x = Parser::parse('a');\n")
	want(t, "estático", f, ok, Sure)
	f, ok = phpFileUses(method, dep, "a.php", "<?php\nuse Acme\\Text\\Parser;\nfunction f(Parser $p) { $p->parse('a'); }\n")
	want(t, "sobre un objeto", f, ok, Maybe)
	got := External("a.php", "<?php\nuse Acme\\Text\\Parser;\nParser::parse('a');\n")
	if !slices.Contains(got, "Parser") || !slices.Contains(got, "parse") {
		t.Errorf("de fuera: %v", got)
	}
}
