package estadoseg

// El estado como CSV: una fila por proyecto. Lo que va en null (no se puede ver o no se sabe) queda en blanco, no en cero.

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
)

var csvColumns = []string{"project", "detail",
	"dependency_alerts", "dependency_critical", "dependency_high", "dependency_medium", "dependency_low", "dependency_unknown", "dependencies_checked",
	"security_findings", "finding_critical", "finding_high", "finding_medium", "finding_low", "finding_unknown",
	"security_analyzed", "secrets_open", "secrets_held", "secrets_detecting", "security_policy", "policy_path", "policy_from"}

// WriteCSV escribe las filas con su cabecera.
func WriteCSV(w io.Writer, rows []ProjectSecurity) error {
	out := csv.NewWriter(w)
	if err := out.Write(csvColumns); err != nil {
		return err
	}
	for _, p := range rows {
		rec := []string{csvText(p.Project), strconv.FormatBool(p.Detail)}
		rec = append(rec, csvCounts(p.Dependencies)...)
		rec = append(rec, csvBool(p.Checked))
		rec = append(rec, csvCounts(p.Findings)...)
		open, held, detecting, present, path, from := "", "", "", "", "", ""
		if p.Secrets != nil {
			open, held = strconv.Itoa(p.Secrets.Open), strconv.Itoa(p.Secrets.Held)
			detecting = strconv.FormatBool(p.Secrets.Detecting)
		}
		if p.Policy != nil {
			present, path, from = strconv.FormatBool(p.Policy.Present), csvText(p.Policy.Path), csvText(p.Policy.From)
		}
		if err := out.Write(append(rec, csvBool(p.Analyzed), open, held, detecting, present, path, from)); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}

func csvCounts(c *SecurityCounts) []string {
	if c == nil {
		return []string{"", "", "", "", "", ""}
	}
	return []string{strconv.Itoa(c.Total), strconv.Itoa(c.Critical), strconv.Itoa(c.High), strconv.Itoa(c.Medium),
		strconv.Itoa(c.Low), strconv.Itoa(c.Unknown)}
}

func csvBool(b *bool) string {
	if b == nil {
		return ""
	}
	return strconv.FormatBool(*b)
}

// csvText evita que una hoja de cálculo lea un nombre como fórmula.
func csvText(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
