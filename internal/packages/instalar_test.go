package packages

import (
	"encoding/json"
	"strings"
	"testing"
)

// Lo que la página de un paquete manda copiar tiene que valer para ese paquete y para esa dirección.
func TestInstalarSegunElPaquete(t *testing.T) {
	place := Place{Base: "http://paquetes.interno:8080", Org: "equipo", Project: "demo", Private: true}
	chart := Version{Version: "sha256:abc", Tags: []string{"1.2.0_b1"}, Manifest: json.RawMessage(`{"config":"` + helmConfig + `"}`)}
	_, login, cmd := Usage(place, Package{Format: OCI, Name: "carta"}, chart)
	if cmd != "helm pull oci://paquetes.interno:8080/equipo/carta --version 1.2.0+b1 --plain-http" || !strings.Contains(login, "helm registry login paquetes.interno:8080") {
		t.Fatalf("chart: %q %q", login, cmd)
	}
	image := Version{Version: "sha256:abc", Tags: []string{"1.0.0"}, Manifest: json.RawMessage(`{}`)}
	if _, _, cmd := Usage(place, Package{Format: OCI, Name: "img"}, image); cmd != "docker pull paquetes.interno:8080/equipo/img:1.0.0" {
		t.Fatal(cmd)
	}
	// Sin TLS, pip no encuentra nada en ese índice si no se le dice que confíe en él; con TLS no se pide.
	_, config, cmd := Usage(place, Package{Format: PyPI, Name: "saludo"}, Version{Version: "1.0.0"})
	for _, text := range []string{config, cmd} {
		if !strings.Contains(text, "--trusted-host paquetes.interno:8080") {
			t.Fatal(text)
		}
	}
	place.Base = "https://paquetes.interno"
	if _, config, cmd := Usage(place, Package{Format: PyPI, Name: "saludo"}, Version{Version: "1.0.0"}); strings.Contains(config+cmd, "trusted-host") {
		t.Fatal(cmd)
	}
}
