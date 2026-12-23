package sbom

import "strings"

// spdxIDs son los identificadores que se dan por buenos. Lo demás se escribe como texto: un documento con un identificador que
// no existe no valida.
var spdxIDs = map[string]bool{}

func init() {
	for _, id := range strings.Fields(`0BSD AFL-3.0 AGPL-3.0 AGPL-3.0-only AGPL-3.0-or-later Apache-1.1 Apache-2.0 Artistic-2.0 BlueOak-1.0.0
		BSD-1-Clause BSD-2-Clause BSD-3-Clause BSD-3-Clause-Clear BSD-4-Clause BSL-1.0 CC-BY-3.0 CC-BY-4.0 CC-BY-SA-4.0 CC0-1.0
		CDDL-1.0 CDDL-1.1 EPL-1.0 EPL-2.0 EUPL-1.2 GPL-2.0 GPL-2.0-only GPL-2.0-or-later GPL-3.0 GPL-3.0-only GPL-3.0-or-later
		ISC LGPL-2.0-only LGPL-2.1 LGPL-2.1-only LGPL-2.1-or-later LGPL-3.0 LGPL-3.0-only LGPL-3.0-or-later MIT MIT-0 MPL-1.1
		MPL-2.0 MS-PL OFL-1.1 PHP-3.01 PostgreSQL Python-2.0 Ruby Unicode-3.0 Unicode-DFS-2016 Unlicense UPL-1.0 W3C WTFPL Zlib
		Classpath-exception-2.0 LLVM-exception`) {
		spdxIDs[id] = true
	}
}

// spdxExpression dice si s es un identificador conocido o una expresión de ellos («MIT OR Apache-2.0»).
func spdxExpression(s string) bool {
	if s == "" {
		return false
	}
	depth, wantID := 0, true
	for _, f := range strings.Fields(strings.ReplaceAll(strings.ReplaceAll(s, "(", " ( "), ")", " ) ")) {
		switch {
		case f == "(" && wantID:
			depth++
		case f == ")" && !wantID && depth > 0:
			depth--
		case (f == "OR" || f == "AND" || f == "WITH") && !wantID:
			wantID = true
		case wantID && spdxIDs[strings.TrimSuffix(f, "+")]:
			wantID = false
		default:
			return false
		}
	}
	return !wantID && depth == 0
}

func cdxLicenses(s string) []cdxLicense {
	switch {
	case s == "":
		return nil
	case spdxIDs[s]:
		return []cdxLicense{{License: &cdxLicenseID{ID: s}}}
	case spdxExpression(s):
		return []cdxLicense{{Expression: s}}
	}
	return []cdxLicense{{License: &cdxLicenseID{Name: s}}}
}
