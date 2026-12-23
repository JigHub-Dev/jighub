package lockfile

import (
	"context"
	"slices"
	"testing"
)

func TestRestricciones(t *testing.T) {
	cases := []struct {
		path, src string
		want      []Constraint
	}{
		{"web/package.json", `{"dependencies":{"a":"^1.2.0","l":"file:../l","x":"npm:y@~2"},"devDependencies":{"d":"3"}}`,
			[]Constraint{{"npm", "a", "^1.2.0", false}, {"npm", "d", "3", true}, {"npm", "y", "~2", false}}},
		{"composer.json", `{"require":{"php":">=8","Acme/Lib":"^2"},"require-dev":[]}`,
			[]Constraint{{"Packagist", "acme/lib", "^2", false}}},
		{"go.mod", "module x\n\nrequire (\n\texample.com/a v1.2.3\n\texample.com/b v1.0.0 // indirect\n)\n",
			[]Constraint{{"Go", "example.com/a", "v1.2.3", false}}},
		{"Cargo.toml", "[dependencies]\nserde = { version = \"1\", features = [\"derive\"] }\nlocal = { path = \"../l\" }\nrand.version = \"0.8\"\n\n[dev-dependencies.insta]\nversion = \"1.3\"\n",
			[]Constraint{{"crates.io", "insta", "1.3", true}, {"crates.io", "rand", "0.8", false}, {"crates.io", "serde", "1", false}}},
		{"pyproject.toml", "[project]\ndependencies = [\n  \"Requests[socks]>=2,<3 ; python_version > '3'\",\n]\n[tool.poetry.dependencies]\npython = \"^3\"\nflask = \"^2.0\"\n",
			[]Constraint{{"PyPI", "flask", "^2.0", false}, {"PyPI", "requests", ">=2,<3", false}}},
		{"requirements-dev.txt", "-r base.txt\npytest>=8  # pruebas\n./local\nDjango_x==4.2 \\\n  --hash=sha256:00\n",
			[]Constraint{{"PyPI", "django-x", "==4.2", true}, {"PyPI", "pytest", ">=8", true}}},
		{"Gemfile", "gem 'rails', '~> 7.0', '>= 7.0.4'\ngem \"puma\"\n",
			[]Constraint{{"RubyGems", "puma", "", false}, {"RubyGems", "rails", "~> 7.0, >= 7.0.4", false}}},
		{"pom.xml", `<project><dependencies><dependency><groupId>g</groupId><artifactId>a</artifactId><version>${v}</version><scope>test</scope></dependency></dependencies></project>`,
			[]Constraint{{"Maven", "g:a", "${v}", true}}},
	}
	for _, c := range cases {
		got, err := Constraints(context.Background(), c.path, []byte(c.src))
		if err != nil {
			t.Errorf("%s: %v", c.path, err)
			continue
		}
		if !slices.Equal(got, c.want) {
			t.Errorf("%s = %+v", c.path, got)
		}
	}
	for _, bad := range []string{"package.json", "Cargo.toml", "pom.xml"} {
		if _, err := Constraints(context.Background(), bad, []byte("{<[")); err == nil {
			t.Errorf("%s roto sin error", bad)
		}
	}
}
