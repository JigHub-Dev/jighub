package osv

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func rows(t *testing.T, ecosystem, src string) []row {
	t.Helper()
	var rec rawRecord
	if err := json.Unmarshal([]byte(src), &rec); err != nil {
		t.Fatal(err)
	}
	return rowsOf(ecosystem, &rec)
}

func TestRegistroAFilas(t *testing.T) {
	got := rows(t, PyPI, `{
		"id": "PYSEC-1", "modified": "2026-01-02T03:04:05Z", "aliases": ["CVE-1"], "details": "Primera línea.\nSegunda.",
		"affected": [
			{"package": {"ecosystem": "PyPI", "name": "Mi_Paquete.Raro"},
			 "ranges": [{"type": "ECOSYSTEM", "events": [{"introduced": "2.0"}, {"fixed": "2.4"}, {"introduced": "0"}, {"fixed": "1.5"}]},
			            {"type": "GIT", "events": [{"introduced": "abc"}]}],
			 "versions": ["1.0", "1.4.0", "3.0", "3.0"]},
			{"package": {"ecosystem": "npm", "name": "otro"}, "ranges": [{"type": "SEMVER", "events": [{"introduced": "0"}]}]}
		]}`)
	if len(got) != 1 {
		t.Fatalf("filas: %+v", got)
	}
	r := got[0]
	if r.Name != "mi-paquete-raro" || r.Summary != "Primera línea." || r.Severity != "" || r.Modified.Year() != 2026 {
		t.Errorf("fila: %+v", r)
	}
	want := []interval{{Intro: "0", Fixed: "1.5"}, {Intro: "2.0", Fixed: "2.4"}}
	if !reflect.DeepEqual(r.Ranges, want) || !reflect.DeepEqual(r.Versions, []string{"3.0"}) {
		t.Errorf("tramos %+v, sueltas %v", r.Ranges, r.Versions)
	}
}

func TestRegistrosQueNoEntran(t *testing.T) {
	const affected = `"affected": [{"package": {"ecosystem": "npm", "name": "a"}, "versions": ["1.0.0"]}]`
	for name, src := range map[string]string{
		"retirado":             `{"id": "X", "withdrawn": "2026-01-01T00:00:00Z", ` + affected + `}`,
		"sin id":               `{` + affected + `}`,
		"otro ecosistema":      `{"id": "X", "affected": [{"package": {"ecosystem": "PyPI", "name": "a"}, "versions": ["1.0.0"]}]}`,
		"solo confirmaciones":  `{"id": "X", "affected": [{"package": {"ecosystem": "npm", "name": "a"}, "ranges": [{"type": "GIT", "events": [{"introduced": "0"}]}]}]}`,
		"nombre desmesurado":   `{"id": "X", "affected": [{"package": {"ecosystem": "npm", "name": "` + strings.Repeat("a", maxName+1) + `"}, "versions": ["1.0.0"]}]}`,
		"id desmesurado":       `{"id": "` + strings.Repeat("a", maxID+1) + `", ` + affected + `}`,
		"sin paquete afectado": `{"id": "X"}`,
	} {
		if got := rows(t, NPM, src); len(got) != 0 {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

// Los nombres de NuGet y Packagist se guardan en minúsculas y Packagist sin la «v»: así llegan las versiones de los proyectos.
func TestNombresYVersionesComoLosDelProyecto(t *testing.T) {
	got := rows(t, Packagist, `{"id": "X", "affected": [{"package": {"ecosystem": "Packagist", "name": "Acme/Lib"},
		"ranges": [{"type": "ECOSYSTEM", "events": [{"introduced": "v1.0.0"}, {"fixed": "v1.2.0"}]}], "versions": ["v3.0.0"]}]}`)
	if len(got) != 1 || got[0].Name != "acme/lib" || !reflect.DeepEqual(got[0].Ranges, []interval{{Intro: "1.0.0", Fixed: "1.2.0"}}) ||
		!reflect.DeepEqual(got[0].Versions, []string{"3.0.0"}) {
		t.Fatalf("%+v", got)
	}
	if n := normalizeName(NuGet, "Newtonsoft.Json"); n != "newtonsoft.json" {
		t.Errorf("NuGet: %q", n)
	}
}

func TestTextoAjeno(t *testing.T) {
	got := rows(t, Maven, `{"id": "X\u0000", "summary": "a\u0000b`+strings.Repeat("ñ", 1000)+`",
		"affected": [{"package": {"ecosystem": "Maven:https://repo.ejemplo", "name": "g:a"}, "versions": ["1\u0000.0"]}]}`)
	if len(got) != 1 || got[0].ID != "X" || got[0].Versions[0] != "1.0" || len([]rune(got[0].Summary)) != maxSummary || strings.ContainsRune(got[0].Summary, 0) {
		t.Fatalf("%+v", got)
	}
}

func TestGravedad(t *testing.T) {
	for src, want := range map[string]string{
		`"database_specific": {"severity": "MODERATE"}`: "medium",
		`"database_specific": {"severity": "CRITICAL"}, "severity": [{"type": "CVSS_V3", "score": "CVSS:3.1/AV:L/AC:H/PR:H/UI:R/S:U/C:L/I:N/A:N"}]`: "critical",
		`"severity": [{"type": "CVSS_V3", "score": "CVSS:3.1/AV:N/AC:L/PR:N/UI:N/S:U/C:H/I:H/A:H"}]`:                                                "critical",
		`"severity": [{"type": "CVSS_V3", "score": "CVSS:3.1/AV:L/AC:L/PR:L/UI:N/S:U/C:H/I:H/A:H"}]`:                                                "high",
		`"severity": [{"type": "CVSS_V3", "score": "CVSS:3.1/AV:N/AC:L/PR:N/UI:R/S:C/C:L/I:L/A:N"}]`:                                                "medium",
		`"severity": [{"type": "CVSS_V4", "score": "CVSS:4.0/AV:N"}]`:                                                                               "",
		`"database_specific": {"severity": 7}`:                                                                                                      "",
	} {
		got := rows(t, NPM, `{"id": "GHSA-1", `+src+`, "affected": [{"package": {"ecosystem": "npm", "name": "a"}, "versions": ["1.0.0"]}]}`)
		if len(got) != 1 || got[0].Severity != want {
			t.Errorf("%s: %+v; quería %q", src, got, want)
		}
	}
	mal := rows(t, NPM, `{"id": "MAL-2026-1", "affected": [{"package": {"ecosystem": "npm", "name": "a"}, "ranges": [{"type": "SEMVER", "events": [{"introduced": "0"}]}]}]}`)
	if len(mal) != 1 || mal[0].Severity != "critical" {
		t.Errorf("malicioso: %+v", mal)
	}
	if score, ok := cvss3("CVSS:3.1/AV:N/AC:L/PR:L/UI:N/S:C/C:H/I:H/A:H"); !ok || score != 9.9 {
		t.Errorf("con alcance cambiado: %v %v", score, ok)
	}
}
