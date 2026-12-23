package lockfile

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestGradleBuild(t *testing.T) {
	check(t, "build.gradle.kts", `val jackson = "2.17.0"
/* implementation("comentada:una:1") */
// implementation("comentada:dos:1")
dependencies {
    implementation("com.fasterxml.jackson.core:jackson-databind:$jackson")
    api(platform("org.ej:bom:1.2"))
    testImplementation("junit:junit:4.13.2")
    implementation("org.ej:sin-version")
    implementation("org.ej:flotante:1.+")
    implementation("org.ej:variable:${noExiste}")
    implementation(group = "org.ej", name = "mapa", version = "3.0")
}
`, "Maven",
		"com.fasterxml.jackson.core:jackson-databind@2.17.0 +",
		"junit:junit@4.13.2 + ~",
		"org.ej:bom@1.2 +",
		"org.ej:mapa@3.0 +")
	check(t, "build.gradle", "dependencies { compile 'a:b:1'; runtimeOnly group: 'c', name: 'd', version: '2' }\n", "Maven", "a:b@1 +", "c:d@2 +")
}

func TestCatalog(t *testing.T) {
	check(t, "gradle/libs.versions.toml", `[versions]
guava = "32.1.2-jre"
[libraries]
guava = { module = "com.google.guava:guava", version.ref = "guava" }
corta = "a:b:1.0"
partes = { group = "c", name = "d", version = "2" }
sin = { module = "e:f" }
[plugins]
k = "org.jetbrains.kotlin.jvm:2.0"
`, "Maven", "a:b@1.0 +", "c:d@2 +", "com.google.guava:guava@32.1.2-jre +")
}

func TestMSBuild(t *testing.T) {
	check(t, "src/App/App.csproj", `<Project Sdk="Microsoft.NET.Sdk">
  <PropertyGroup><SerilogVersion>3.1.1</SerilogVersion></PropertyGroup>
  <ItemGroup>
    <PackageReference Include="Newtonsoft.Json" Version="13.0.3" />
    <PackageReference Include="Serilog" Version="$(SerilogVersion)" />
    <PackageReference Include="Fijada"><Version>[2.0.0]</Version></PackageReference>
    <PackageReference Include="Flotante" Version="1.*" />
    <PackageReference Include="Rango" Version="[1.0,2.0)" />
    <PackageReference Include="Central" />
    <ProjectReference Include="..\Lib\Lib.csproj" />
  </ItemGroup>
</Project>`, "NuGet", "Fijada@2.0.0 +", "Newtonsoft.Json@13.0.3 +", "Serilog@3.1.1 +")
	check(t, "Directory.Packages.props", `<Project><ItemGroup><PackageVersion Include="Central" Version="4.0.0"/></ItemGroup></Project>`,
		"NuGet", "Central@4.0.0 +")
	check(t, "packages.config", `<?xml version="1.0"?><packages><package id="NLog" version="5.0.0" /><package id="xunit" version="2.4" developmentDependency="true"/></packages>`,
		"NuGet", "NLog@5.0.0 +", "xunit@2.4 + ~")
}

func TestGemfileAndComposerJSON(t *testing.T) {
	check(t, "Gemfile", `source "https://rubygems.org"
gem "rails", "7.0.4"
gem 'rack', '= 2.2.8', require: false
gem "puma", "~> 6.0"
gem "pg", ">= 1", "< 2"
# gem "comentada", "1.0"
`, "RubyGems", "rack@2.2.8 +", "rails@7.0.4 +")
	check(t, "composer.json", `{"require":{"php":">=8.1","psr/log":"3.0.0","monolog/monolog":"^3"},"require-dev":{"phpunit/phpunit":"v11.0.0"}}`,
		"Packagist", "phpunit/phpunit@11.0.0 + ~", "psr/log@3.0.0 +")
	check(t, "composer.json", `{"require":[]}`, "Packagist")
}

func TestShadow(t *testing.T) {
	got := Shadow([]string{"a/build.gradle", "a/gradle.lockfile", "b/build.gradle", "gradle/libs.versions.toml", "Gemfile", "Gemfile.lock",
		"web/composer.json", "api/composer.lock", "x/x.csproj", "x/packages.lock.json", "Directory.Packages.props", "y/y.csproj"})
	want := []string{"a/gradle.lockfile", "b/build.gradle", "Gemfile.lock", "web/composer.json", "api/composer.lock", "x/packages.lock.json", "y/y.csproj"}
	if !slices.Equal(got, want) {
		t.Errorf("%v", got)
	}
}

func TestReadPOM(t *testing.T) {
	p, err := ReadPOM(context.Background(), []byte(`<project><parent><groupId>org.ej</groupId></parent><artifactId>app</artifactId>
<dependencies><dependency><groupId>${project.groupId}</groupId><artifactId>lib</artifactId></dependency></dependencies></project>`))
	if err != nil || p.Group != "org.ej" || p.Artifact != "app" || !slices.Equal(p.Dependencies, []string{"org.ej:lib"}) {
		t.Fatalf("%+v %v", p, err)
	}
}

// Entradas hostiles: ni entidades propias o externas, ni XML sin fondo, ni líneas enormes.
func TestDeclaredHostile(t *testing.T) {
	ctx := context.Background()
	for path, data := range map[string]string{
		"a.csproj":        `<?xml version="1.0"?><!DOCTYPE p [<!ENTITY a SYSTEM "file:///etc/passwd">]><Project>&a;</Project>`,
		"b.csproj":        "<Project>&nadie;</Project>",
		"c.csproj":        "<Project>" + strings.Repeat("<a>", 100_000),
		"packages.config": `<!DOCTYPE p [<!ENTITY a "aaaa">]><packages/>`,
		"composer.json":   strings.Repeat("[", 100_000),
	} {
		if _, err := Parse(ctx, path, []byte(data)); err == nil {
			t.Errorf("%s: se esperaba un error", path)
		}
	}
	start := time.Now()
	for _, path := range []string{"build.gradle", "Gemfile", "libs.versions.toml"} {
		if _, err := Parse(ctx, path, []byte(strings.Repeat("implementation(\"a", 1<<18))); err != nil {
			t.Errorf("%s: %v", path, err)
		}
		if _, err := Parse(ctx, path, []byte(strings.Repeat("/*\n", 1<<18))); err != nil {
			t.Errorf("%s: %v", path, err)
		}
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Fatalf("tardó %s", d)
	}
}
