package deps

import "testing"

// El paquete que publica cada manifiesto; los privados de npm y lo que no declara nombre no cuentan.
func TestPaqueteQuePublicaUnManifiesto(t *testing.T) {
	for _, c := range []struct{ path, data, eco, name string }{
		{"go.mod", "// x\nmodule example.com/lib\n\ngo 1.22\n", "Go", "example.com/lib"},
		{"web/package.json", `{"name":"@acme/ui","version":"1.0.0"}`, "npm", "@acme/ui"},
		{"package.json", `{"name":"app","private":true}`, "", ""},
		{"Cargo.toml", "[workspace]\n\n[package] # el nuestro\nname = \"caja\"\n", "crates.io", "caja"},
		{"Cargo.toml", "[dependencies]\nname = \"no\"\n", "crates.io", ""},
		{"pyproject.toml", "[tool.poetry]\nname = 'Mi_Paquete.Util'\n", "PyPI", "mi-paquete-util"},
		{"composer.json", `{"name":"Acme/Lib"}`, "Packagist", "acme/lib"},
		{"pom.xml", "<project><parent><groupId>com.acme</groupId><artifactId>padre</artifactId></parent><artifactId>lib</artifactId></project>", "Maven", "com.acme:lib"},
		{"src/Lib/Lib.csproj", "<Project><PropertyGroup><PackageId>Acme.Lib</PackageId></PropertyGroup></Project>", "NuGet", "Acme.Lib"},
		{"App.csproj", "<Project/>", "NuGet", ""},
		{"caja.gemspec", "Gem::Specification.new do |s|\n  s.name = 'caja'\nend\n", "RubyGems", "caja"},
	} {
		eco, name := publishedIn(c.path, []byte(c.data))
		if name != c.name || c.name != "" && eco != c.eco {
			t.Errorf("%s: %q %q, quería %q %q", c.path, eco, name, c.eco, c.name)
		}
	}
}
