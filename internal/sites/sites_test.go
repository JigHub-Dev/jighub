package sites

import (
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestParseDomain(t *testing.T) {
	const base = "https://hub.empresa.com"
	for _, bad := range []string{
		"hub.empresa.com", "HUB.empresa.com.", "sitios.hub.empresa.com", "empresa.com", "sitios.empresa.com", "com", "localhost",
		"10.0.0.1", "1.2.3.4:80", "https://otro.com", "otro.com/ruta", "otro.com:0", "otro.com:70000", "malo_dominio.com",
	} {
		if got, err := ParseDomain(bad, base); err == nil {
			t.Errorf("%q: admitido como %q", bad, got)
		}
	}
	for in, want := range map[string]string{"paginas.dev": "paginas.dev", "Sitios.Otra.Empresa.dev.": "sitios.otra.empresa.dev", "paginas.dev:8443": "paginas.dev:8443"} {
		if got, err := ParseDomain(in, base); err != nil || got != want {
			t.Errorf("%q: %q, %v (se esperaba %q)", in, got, err, want)
		}
	}
	// En desarrollo jighub vive en localhost: sus subdominios no valen, otro nombre reservado sí.
	if _, err := ParseDomain("sitios.localhost:8080", "http://localhost:8080"); err == nil {
		t.Error("un subdominio de localhost no vale si jighub es localhost")
	}
	if _, err := ParseDomain("sitios.test:8080", "http://localhost:8080"); err != nil {
		t.Error(err)
	}
}

func TestHostLabel(t *testing.T) {
	for host, want := range map[string]struct {
		label string
		ours  bool
	}{
		"a--b.paginas.dev":      {"a--b", true},
		"A--B.Paginas.Dev.:443": {"a--b", true},
		"paginas.dev":           {"", true},
		"x.y.paginas.dev":       {"", true}, // de más: de sitios, pero no hay nada
		"otrapaginas.dev":       {"", false},
		"hub.empresa.com":       {"", false},
	} {
		label, ours := HostLabel(host, "paginas.dev")
		if label != want.label || ours != want.ours {
			t.Errorf("%s: %q %v", host, label, ours)
		}
	}
}

func TestLabelNoEsAmbigua(t *testing.T) {
	if got := Label("equipo", "web", uuid.New()); got != "web--equipo" {
		t.Errorf("forma llana: %q", got)
	}
	// Nombres que con la forma llana se confundirían con otro par, con una vista previa o con un nombre reservado de DNS.
	long := strings.Repeat("a", 60)
	seen := map[string]string{}
	// Cada caso es un proyecto distinto, aunque sus nombres se parezcan.
	for _, c := range []struct{ org, project string }{
		{"c", "a--b"}, {"b--c", "a"}, {"equipo", "ver12"}, {"equipo", "xn"}, {"equipo", "a.b"},
		{"equipo", "a_b"}, {"equipo", long}, {"equipo", long}, {long, long}, {"equipo", "-"},
	} {
		l := Label(c.org, c.project, uuid.New())
		if len(l) > maxLabel || !dnsLabel.MatchString(l) || strings.Contains(l, "--") {
			t.Errorf("%s/%s: etiqueta %q", c.org, c.project, l)
		}
		if label, tx := SplitPreview(l); tx != 0 || label != l {
			t.Errorf("%s/%s: %q pasa por una vista previa", c.org, c.project, l)
		}
		key := c.org + "/" + c.project
		if prev, dup := seen[l]; dup {
			t.Errorf("%s y %s comparten %q", prev, key, l)
		}
		seen[l] = key
	}
}

func TestVistaPrevia(t *testing.T) {
	host, ok := PreviewLabel("web--equipo", 12)
	if !ok || host != "ver12--web--equipo" {
		t.Fatal(host, ok)
	}
	if label, tx := SplitPreview(host); label != "web--equipo" || tx != 12 {
		t.Error(label, tx)
	}
	if _, ok := PreviewLabel("web--equipo", 0); ok {
		t.Error("@0 no existe")
	}
	if _, ok := PreviewLabel(strings.Repeat("a", maxLabel), 9_999_999_999); !ok {
		t.Error("la etiqueta más larga cabe con el prefijo más largo")
	}
}

func TestRutasNoSalenDeLaCarpeta(t *testing.T) {
	for _, bad := range []string{
		"", "a", "/..", "/../x", "/a/../../x", "/a/..", "/./a", "//a", "/a//b", "/.env", "/.git/config", "/a/.secreto",
		"/a\\..\\b", "/a\x00b", "/" + strings.Repeat("a", 3000),
	} {
		if got, ok := FilePath("docs/sitio", bad); ok {
			t.Errorf("%q: admitida como %q", bad, got)
		}
	}
	for in, want := range map[string]string{
		"/": "docs/sitio/index.html", "/a/": "docs/sitio/a/index.html", "/a.css": "docs/sitio/a.css",
		"/.well-known/x.txt": "docs/sitio/.well-known/x.txt", "/a..b": "docs/sitio/a..b",
	} {
		if got, ok := FilePath("docs/sitio", in); !ok || got != want {
			t.Errorf("%q: %q %v", in, got, ok)
		}
	}
	for _, bad := range []string{"..", "a/../b", ".git", "a/.oculto", "a\\b"} {
		if got, err := CleanFolder(bad); err == nil {
			t.Errorf("carpeta %q admitida como %q", bad, got)
		}
	}
	if got, err := CleanFolder(" /docs/sitio/ "); err != nil || got != "docs/sitio" {
		t.Error(got, err)
	}
	for _, bad := range []string{"https://malo.com", "//malo.com", "/\\malo.com", "a", "", "/a\nb"} {
		if LocalPath(bad) {
			t.Errorf("%q no es un destino del mismo sitio", bad)
		}
	}
}

func TestTipoPorExtension(t *testing.T) {
	for name, want := range map[string]string{"a.HTML": "text/html; charset=utf-8", "a.js": "text/javascript; charset=utf-8", "a": "application/octet-stream", "a.exe": "application/octet-stream"} {
		if got := ContentType(name); got != want {
			t.Errorf("%s: %s", name, got)
		}
	}
}
