package osv

// De un registro de OSV (https://ossf.github.io/osv-schema/) a las filas que se guardan: una por paquete afectado, con lo
// justo para casar su versión.

import (
	"encoding/json"
	"math"
	"slices"
	"strings"
	"time"
)

// Topes de lo que se guarda de un registro: es texto ajeno.
const (
	maxID        = 128
	maxName      = 512
	maxSummary   = 300 // runas
	maxAliases   = 20
	maxIntervals = 200
	maxVersions  = 20000 // lo que se mira; se guardan solo las que no cubre un tramo
)

type rawRecord struct {
	ID               string          `json:"id"`
	Modified         string          `json:"modified"`
	Withdrawn        string          `json:"withdrawn"`
	Summary          string          `json:"summary"`
	Details          string          `json:"details"`
	Aliases          []string        `json:"aliases"`
	Severity         []rawSeverity   `json:"severity"`
	DatabaseSpecific json.RawMessage `json:"database_specific"`
	Affected         []rawAffected   `json:"affected"`
}

type rawSeverity struct {
	Type  string `json:"type"`
	Score string `json:"score"`
}

type rawAffected struct {
	Package struct {
		Ecosystem string `json:"ecosystem"`
		Name      string `json:"name"`
	} `json:"package"`
	Severity          []rawSeverity   `json:"severity"`
	DatabaseSpecific  json.RawMessage `json:"database_specific"`
	EcosystemSpecific json.RawMessage `json:"ecosystem_specific"`
	Ranges            []struct {
		Type   string              `json:"type"`
		Events []map[string]string `json:"events"`
	} `json:"ranges"`
	Versions []string `json:"versions"`
}

// row es una fila de osv_affected, con los nombres que lee InsertOSVAffected.
type row struct {
	Name     string     `json:"name"`
	ID       string     `json:"id"`
	Aliases  []string   `json:"aliases"`
	Summary  string     `json:"summary"`
	Severity string     `json:"severity"`
	Ranges   []interval `json:"ranges"`
	Versions []string   `json:"versions"`
	Modified time.Time  `json:"modified"`
}

// size es más o menos lo que ocupa la fila en la base, para JIGHUB_OSV_MAX_MB.
func (r row) size() int64 {
	n := 100 + 2*len(r.Name) + 2*len(r.ID) + len(r.Summary) // nombre e id van también en el índice
	for _, a := range r.Aliases {
		n += len(a) + 4
	}
	for _, i := range r.Ranges {
		n += len(i.Intro) + len(i.Fixed) + len(i.Last) + 24
	}
	for _, v := range r.Versions {
		n += len(v) + 4
	}
	return int64(n)
}

// clean quita el NUL, que PostgreSQL no admite en un texto: uno solo tumbaría la ingesta entera.
func clean(s string) string { return strings.ReplaceAll(s, "\x00", "") }

func usable(s string, limit int) bool { return s != "" && len(s) <= limit }

// rowsOf son las filas de rec para ecosystem; ninguna si está retirado o no dice nada que se pueda casar.
func rowsOf(ecosystem string, rec *rawRecord) []row {
	id := clean(rec.ID)
	if rec.Withdrawn != "" || !usable(id, maxID) {
		return nil
	}
	compare := comparatorFor(ecosystem)
	var names []string
	ranges := map[string][]interval{}
	versions := map[string][]string{}
	severities := map[string]string{}
	general := severityOf(rec.Severity, rec.DatabaseSpecific)
	for _, a := range rec.Affected {
		// Maven puede llevar detrás el repositorio («Maven:https://…»).
		if eco := a.Package.Ecosystem; eco != ecosystem && !strings.HasPrefix(eco, ecosystem+":") {
			continue
		}
		name := normalizeName(ecosystem, clean(a.Package.Name))
		if !usable(name, maxName) {
			continue
		}
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
		for _, r := range a.Ranges {
			if r.Type == "SEMVER" || r.Type == "ECOSYSTEM" { // los de GIT van por confirmaciones
				ranges[name] = append(ranges[name], intervalsOf(ecosystem, compare, r.Events)...)
			}
		}
		versions[name] = append(versions[name], a.Versions...)
		own := severityOf(a.Severity, a.DatabaseSpecific, a.EcosystemSpecific)
		if severityRank(own) > severityRank(severities[name]) {
			severities[name] = own
		}
	}
	if len(names) == 0 {
		return nil
	}
	aliases := make([]string, 0, min(len(rec.Aliases), maxAliases))
	for _, a := range rec.Aliases {
		if a = clean(a); usable(a, maxID) && len(aliases) < maxAliases {
			aliases = append(aliases, a)
		}
	}
	summary := rec.Summary
	if summary == "" { // muchos de PyPI solo traen la explicación larga: vale su primera línea
		summary, _, _ = strings.Cut(strings.TrimSpace(rec.Details), "\n")
	}
	summary = strings.TrimSpace(clean(summary))
	if runes := []rune(summary); len(runes) > maxSummary {
		summary = string(runes[:maxSummary-1]) + "…"
	}
	modified, err := time.Parse(time.RFC3339, rec.Modified)
	if err != nil {
		modified = time.Time{}
	}
	var out []row
	for _, name := range names {
		iv := ranges[name]
		if len(iv) > maxIntervals {
			iv = iv[:maxIntervals]
		}
		extra := []string{}
		seen := map[string]bool{}
		for _, v := range versions[name][:min(len(versions[name]), maxVersions)] {
			if v = normalizeVersion(ecosystem, clean(v)); usable(v, maxVersionLen) && !seen[v] && !affected(compare, v, iv, nil) {
				seen[v] = true
				extra = append(extra, v)
			}
		}
		if len(iv) == 0 && len(extra) == 0 {
			continue
		}
		severity := general
		if severity == "" {
			severity = severities[name]
		}
		if severity == "" && strings.HasPrefix(id, "MAL-") { // un paquete malicioso no trae gravedad
			severity = "critical"
		}
		if iv == nil {
			iv = []interval{}
		}
		out = append(out, row{Name: name, ID: id, Aliases: aliases, Summary: summary, Severity: severity, Ranges: iv, Versions: extra, Modified: modified})
	}
	return out
}

// intervalsOf convierte los eventos de un rango en tramos. Van en orden de versión (estable: a igual versión, el del autor).
func intervalsOf(ecosystem string, compare comparator, events []map[string]string) []interval {
	type event struct{ kind, version string }
	var list []event
	for _, e := range events {
		for _, kind := range []string{"introduced", "fixed", "last_affected"} {
			if v := normalizeVersion(ecosystem, clean(e[kind])); usable(v, maxVersionLen) {
				list = append(list, event{kind, v})
			}
		}
		if len(list) >= 4*maxIntervals {
			break
		}
	}
	slices.SortStableFunc(list, func(a, b event) int {
		za, zb := a.kind == "introduced" && a.version == "0", b.kind == "introduced" && b.version == "0"
		switch {
		case za && zb:
			return 0
		case za:
			return -1
		case zb:
			return 1
		}
		c, _ := compare(a.version, b.version)
		return c
	})
	var out []interval
	open := ""
	for _, e := range list {
		switch {
		case e.kind == "introduced":
			if open == "" {
				open = e.version
			}
		case open == "": // un cierre sin apertura no dice nada
		case e.kind == "fixed":
			out = append(out, interval{Intro: open, Fixed: e.version})
			open = ""
		default:
			out = append(out, interval{Intro: open, Last: e.version})
			open = ""
		}
	}
	if open != "" {
		out = append(out, interval{Intro: open})
	}
	return out
}

// severityOf usa la etiqueta de database_specific (o ecosystem_specific) y, sin ella, la calcula del vector CVSS 3.
func severityOf(cvss []rawSeverity, specific ...json.RawMessage) string {
	for _, raw := range specific {
		var s struct {
			Severity any `json:"severity"`
		}
		if len(raw) == 0 || json.Unmarshal(raw, &s) != nil {
			continue
		}
		label, _ := s.Severity.(string)
		switch strings.ToUpper(label) {
		case "CRITICAL":
			return "critical"
		case "HIGH":
			return "high"
		case "MODERATE", "MEDIUM":
			return "medium"
		case "LOW":
			return "low"
		}
	}
	for _, s := range cvss {
		if s.Type == "CVSS_V3" {
			if score, ok := cvss3(s.Score); ok {
				return rating(score)
			}
		}
	}
	return ""
}

func rating(score float64) string {
	switch {
	case score >= 9:
		return "critical"
	case score >= 7:
		return "high"
	case score >= 4:
		return "medium"
	case score > 0:
		return "low"
	}
	return ""
}

var cvss3Weights = map[string]map[string]float64{
	"AV": {"N": 0.85, "A": 0.62, "L": 0.55, "P": 0.2},
	"AC": {"L": 0.77, "H": 0.44},
	"PR": {"N": 0.85, "L": 0.62, "H": 0.27},
	"UI": {"N": 0.85, "R": 0.62},
	"S":  {"U": 0, "C": 1},
	"C":  {"H": 0.56, "L": 0.22, "N": 0},
	"I":  {"H": 0.56, "L": 0.22, "N": 0},
	"A":  {"H": 0.56, "L": 0.22, "N": 0},
}

// cvss3 es la puntuación base de un vector «CVSS:3.x/AV:N/…» (https://www.first.org/cvss/v3.1/specification-document).
func cvss3(vector string) (float64, bool) {
	m := map[string]float64{}
	for _, part := range strings.Split(vector, "/") {
		k, v, _ := strings.Cut(part, ":")
		if weights, known := cvss3Weights[k]; known {
			w, ok := weights[v]
			if !ok {
				return 0, false
			}
			m[k] = w
		}
	}
	if len(m) != len(cvss3Weights) {
		return 0, false
	}
	changed := m["S"] == 1
	if changed { // con alcance cambiado los privilegios pesan menos
		switch m["PR"] {
		case 0.62:
			m["PR"] = 0.68
		case 0.27:
			m["PR"] = 0.5
		}
	}
	iss := 1 - (1-m["C"])*(1-m["I"])*(1-m["A"])
	impact := 6.42 * iss
	if changed {
		impact = 7.52*(iss-0.029) - 3.25*math.Pow(iss-0.02, 15)
	}
	if impact <= 0 {
		return 0, true
	}
	total := impact + 8.22*m["AV"]*m["AC"]*m["PR"]*m["UI"]
	if changed {
		total *= 1.08
	}
	// El redondeo hacia arriba a una décima de la especificación 3.1.
	n := int(math.Round(math.Min(total, 10) * 100000))
	if n%10000 == 0 {
		return float64(n) / 100000, true
	}
	return float64(n/10000+1) / 10, true
}
