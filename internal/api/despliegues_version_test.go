package api_test

import "testing"

// Un despliegue se pide por tx o por versión, no por los dos.
func TestDesplegarPorVersionNoAdmiteTambienElCambio(t *testing.T) {
	f := setup(t)
	token := f.token(t, f.ana, f.ana, "project.read", "project.deploy")
	code, o, _ := f.send("POST", "/api/v1/projects/acme/cerrado/deployments", token, `{"environment":"pruebas","tx":2,"release":"v1"}`)
	if code == 201 {
		t.Fatalf("admitió los dos: %v", o)
	}
}
