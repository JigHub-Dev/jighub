package config

import "testing"

func TestBillingSoloAdmiteSim(t *testing.T) {
	t.Setenv("HOME", "/home/x")
	c, err := FromEnv()
	if err != nil || c.Billing != "sim" {
		t.Fatalf("por defecto debe ser sim: %v %q", err, c.Billing)
	}
	t.Setenv("JIGHUB_BILLING", "stripe")
	if _, err := FromEnv(); err == nil {
		t.Fatal("un proveedor de pago real no existe todavía y debe fallar")
	}
}
