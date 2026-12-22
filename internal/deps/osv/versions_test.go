package osv

import "testing"

// Cada cadena va de menor a mayor; los grupos entre llaves son la misma versión escrita de otra forma.
func TestOrdenDeVersiones(t *testing.T) {
	for _, c := range []struct {
		ecosystem string
		ascending [][]string
	}{
		{NPM, [][]string{{"1.0.0-alpha"}, {"1.0.0-alpha.1"}, {"1.0.0-alpha.beta"}, {"1.0.0-beta"}, {"1.0.0-beta.2"}, {"1.0.0-beta.11"}, {"1.0.0-rc.1"},
			{"1.0.0", "v1.0.0", "1.0", "1", "1.0.0+build.7"}, {"1.2.9"}, {"1.2.10"}, {"2.0.0"}, {"10.0.0"}}},
		{Go, [][]string{{"0.0.0-20210101000000-abcdef123456"}, {"0.0.0-20220101000000-123456abcdef"}, {"0.1.0"}, {"1.2.3-0.20220101000000-abcdefabcdef"},
			{"1.2.3"}, {"2.0.0", "2.0.0+incompatible"}}},
		{Crates, [][]string{{"0.2.0"}, {"0.10.0-pre"}, {"0.10.0"}}},
		{NuGet, [][]string{{"1.0.0-Beta", "1.0.0-beta"}, {"1.0.0", "1.0.0.0", "1.0"}, {"1.0.0.1"}, {"1.0.1"}}},
		{PyPI, [][]string{{"1.0.dev0"}, {"1.0a1.dev1"}, {"1.0a1", "1.0alpha1", "1.0-a.1"}, {"1.0a2"}, {"1.0b1", "1.0beta1"},
			{"1.0rc1", "1.0RC1", "1.0c1", "1.0preview1"}, {"1.0", "1.0.0", "v1.0"}, {"1.0+abc"}, {"1.0+1"}, {"1.0.post1.dev1"},
			{"1.0.post1", "1.0-1", "1.0rev1"}, {"1.1.dev1"}, {"1.1"}, {"2024.1"}, {"1!0.1"}}},
		{RubyGems, [][]string{{"1.0.0.a"}, {"1.0.0.b"}, {"1.0.0.beta2"}, {"1.0.0.beta10"}, {"1.0.0-rc1"}, {"1.0.0.rc1"}, {"1.0.0.rc2"},
			{"1.0", "1.0.0", "1"}, {"1.0.1"}, {"5.2.4"}, {"5.2.4.3"}}},
		{Maven, [][]string{{"1-alpha"}, {"1-alpha1", "1-a1", "1.0-alpha-1"}, {"1-beta"}, {"1-milestone"}, {"1-rc", "1-cr"}, {"1-SNAPSHOT"},
			{"1", "1.0", "1.0.0", "1-ga", "1.0.0.Final", "1.0.0.RELEASE"}, {"1-sp"}, {"1-abc"}, {"1-1"}, {"1.1"}, {"2.9.10"}, {"2.9.10.1"},
			{"2.9.10.8"}, {"31.1-jre"}, {"32.0.0-android"}}},
		{Packagist, [][]string{{"1.0.0-dev"}, {"1.0.0-alpha1"}, {"1.0.0-beta1-dev"}, {"1.0.0-beta1"}, {"1.0.0-beta2"}, {"1.0.0-beta10"},
			{"1.0.0-RC1", "1.0.0rc1"}, {"1.0.0", "v1.0.0", "1.0.0.0", "1.0"}, {"1.0.0-p1", "1.0.0-patch1", "1.0.0-pl1"}, {"2.0"}}},
	} {
		compare := comparatorFor(c.ecosystem)
		for i, group := range c.ascending {
			for _, a := range group {
				for j, other := range c.ascending {
					for _, b := range other {
						want := 0
						switch {
						case i < j:
							want = -1
						case i > j:
							want = 1
						}
						got, ok := compare(a, b)
						if got = min(max(got, -1), 1); !ok || got != want {
							t.Errorf("%s: comparar(%q, %q) = %d, %v; quería %d", c.ecosystem, a, b, got, ok, want)
						}
					}
				}
			}
		}
	}
}

func TestVersionesQueNoSeEntienden(t *testing.T) {
	for ecosystem, version := range map[string]string{NPM: "latest", Go: "devel", Crates: "1.2.3.4", PyPI: "uno", RubyGems: "1.0 beta",
		Maven: "", Packagist: "dev-master", NuGet: "1.x", "Otro": "1.0.0"} {
		if _, ok := comparatorFor(ecosystem)(version, "1.0.0"); ok {
			t.Errorf("%s: %q no debería entenderse", ecosystem, version)
		}
	}
}

func TestTramosYArregladas(t *testing.T) {
	compare := comparatorFor(NPM)
	ranges := []interval{{Intro: "0", Fixed: "1.2.0"}, {Intro: "1.3.0", Fixed: "1.3.5"}, {Intro: "2.0.0", Last: "2.1.0"}}
	for _, c := range []struct {
		version string
		hit     bool
		fixed   string
	}{
		{"0.0.1", true, "1.2.0"},
		{"1.1.9", true, "1.2.0"},
		{"1.2.0", false, ""},
		{"1.2.9", false, ""},
		{"1.3.0", true, "1.3.5"},
		{"1.3.5", false, ""},
		{"2.1.0", true, ""},
		{"2.1.1", false, ""},
		{"3.0.0", true, ""}, // la suelta
		{"no-es-version", false, ""},
	} {
		versions := []string{"3.0.0"}
		if got := affected(compare, c.version, ranges, versions); got != c.hit {
			t.Errorf("%s: afectada = %v", c.version, got)
		} else if got && fixedIn(compare, c.version, ranges, versions) != c.fixed {
			t.Errorf("%s: arreglada en %q; quería %q", c.version, fixedIn(compare, c.version, ranges, versions), c.fixed)
		}
	}
	// Sin final y desde siempre: hasta lo que no se entiende.
	if !affected(compare, "raro", []interval{{Intro: "0"}}, nil) {
		t.Error("desde siempre y sin arreglo afecta a cualquier versión")
	}
	// La arreglada de una rama que cae dentro de otro tramo no sirve.
	overlap := []interval{{Intro: "0", Fixed: "1.5.0"}, {Intro: "1.4.0", Fixed: "1.6.0"}}
	if got := fixedIn(compare, "1.0.0", overlap, nil); got != "1.6.0" {
		t.Errorf("arreglada = %q; quería 1.6.0", got)
	}
}
