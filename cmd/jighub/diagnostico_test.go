package main

import (
	"slices"
	"strings"
	"testing"
)

func TestAjustesSinSecretos(t *testing.T) {
	sale := ajustesSinSecretos([]string{"HOME=/root", "JIGHUB_SECRET_KEY=abc123", "JIGHUB_METRICS_TOKEN=12345", "JIGHUB_OSV=off",
		"JIGHUB_MAX_INDEXING=4", "JIGHUB_SMTP_PASS=clave", "JIGHUB_SMTP_FROM=", "JIGHUB_DATABASE_URL=postgres://u:p@h/b",
		"JIGHUB_MODE=cloud", "JIGHUB_ORG_NAME=Acme"})
	quiere := []string{"JIGHUB_DATABASE_URL=(puesta)", "JIGHUB_MAX_INDEXING=4", "JIGHUB_METRICS_TOKEN=(puesta)", "JIGHUB_MODE=cloud",
		"JIGHUB_ORG_NAME=(puesta)", "JIGHUB_OSV=off", "JIGHUB_SECRET_KEY=(puesta)", "JIGHUB_SMTP_FROM=(vacía)", "JIGHUB_SMTP_PASS=(puesta)"}
	if !slices.Equal(sale, quiere) {
		t.Errorf("ajustes:\n%s", strings.Join(sale, "\n"))
	}
}

func TestTapar(t *testing.T) {
	sale := tapar("falla postgres://jighub:s3cr3to@db:5432/x y el aviso a ana@example.com rebotó")
	if strings.Contains(sale, "s3cr3to") || strings.Contains(sale, "example.com") || !strings.Contains(sale, "db:5432") {
		t.Errorf("sin tapar: %s", sale)
	}
}
