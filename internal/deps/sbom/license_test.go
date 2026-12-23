package sbom

import (
	"bytes"
	"testing"

	"jighub/internal/deps/lockfile"
)

func TestLicenciaEnElDocumento(t *testing.T) {
	for in, want := range map[string]bool{"MIT": true, "(MIT OR Apache-2.0)": true, "GPL-2.0-only WITH Classpath-exception-2.0": true,
		"Apache-2.0+": true, "UNLICENSED": false, "SEE LICENSE IN x": false, "MIT OR": false, "(MIT": false, "": false} {
		if spdxExpression(in) != want {
			t.Errorf("%q: %v", in, !want)
		}
	}
	d := Doc{Project: "demo", Tx: 1, Created: doc.Created, Packages: []lockfile.Package{
		{Ecosystem: "npm", Name: "a", Version: "1", License: "MIT"},
		{Ecosystem: "npm", Name: "b", Version: "1", License: "UNLICENSED"},
	}}
	var spdx, cdx bytes.Buffer
	if err := SPDX(&spdx, d); err != nil {
		t.Fatal(err)
	}
	if err := CycloneDX(&cdx, d); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(spdx.Bytes(), []byte(`"licenseDeclared": "MIT"`)) || !bytes.Contains(spdx.Bytes(), []byte("dice: UNLICENSED")) {
		t.Errorf("SPDX: %s", spdx.String())
	}
	if !bytes.Contains(cdx.Bytes(), []byte(`"id": "MIT"`)) || !bytes.Contains(cdx.Bytes(), []byte(`"name": "UNLICENSED"`)) {
		t.Errorf("CycloneDX: %s", cdx.String())
	}
}
