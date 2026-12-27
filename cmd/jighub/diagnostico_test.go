package main

import (
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"jighub/internal/obs"
)

func TestAjustesSinSecretos(t *testing.T) {
	sale := ajustesSinSecretos(enTerminal(), []string{"HOME=/root", "JIGHUB_SECRET_KEY=abc123", "JIGHUB_METRICS_TOKEN=12345", "JIGHUB_OSV=off",
		"JIGHUB_MAX_INDEXING=4", "JIGHUB_SMTP_PASS=clave", "JIGHUB_SMTP_FROM=", "JIGHUB_DATABASE_URL=postgres://u:p@h/b",
		"JIGHUB_MODE=cloud", "JIGHUB_ORG_NAME=Acme"})
	quiere := []string{"JIGHUB_DATABASE_URL=(puesta)", "JIGHUB_MAX_INDEXING=4", "JIGHUB_METRICS_TOKEN=(puesta)", "JIGHUB_MODE=cloud",
		"JIGHUB_ORG_NAME=(puesta)", "JIGHUB_OSV=off", "JIGHUB_SECRET_KEY=(puesta)", "JIGHUB_SMTP_FROM=(vacía)", "JIGHUB_SMTP_PASS=(puesta)"}
	if !slices.Equal(sale, quiere) {
		t.Errorf("ajustes:\n%s", strings.Join(sale, "\n"))
	}
}

func TestTapar(t *testing.T) {
	sale := tapar("falla postgres://jighub:s3cr3to@db:5432/x y el aviso a ana@example.com rebotó", nil)
	if strings.Contains(sale, "s3cr3to") || strings.Contains(sale, "example.com") || !strings.Contains(sale, "db:5432") {
		t.Errorf("sin tapar: %s", sale)
	}
}

func TestTaparLoQueRepitaUnError(t *testing.T) {
	entorno := []string{"JIGHUB_SECRET_KEY=abcdef123456", "JIGHUB_DATABASE_URL=postgres://jighub:pa55word9@db/x",
		"JIGHUB_ALERT_WEBHOOK_URL=https://hooks.example.com/T1/XYZsecreto", "JIGHUB_MODE=cloud"}
	sale := tapar("clave abcdef123456; host=db password=otra9999 ; Post https://hooks.example.com/T1/XYZsecreto falló; "+
		"pa55word9; jh_agt_AAAABBBBCCCC; /home/marta/datos; modo cloud", entorno)
	for _, mal := range []string{"abcdef123456", "otra9999", "XYZsecreto", "pa55word9", "AAAABBBB", "marta"} {
		if strings.Contains(sale, mal) {
			t.Errorf("enseña %q: %s", mal, sale)
		}
	}
	if !strings.Contains(sale, "modo cloud") || !strings.Contains(sale, "/home/«usuario»/datos") {
		t.Errorf("tapó de más: %s", sale)
	}
}

func TestDiagnosticoRegistro(t *testing.T) {
	var b strings.Builder
	diagnosticoRegistro(enTerminal(), &b, []obs.Reciente{{Level: slog.LevelWarn, Message: "no se pudo leer", Count: 3, Last: time.Unix(0, 0)}}, true)
	if !strings.Contains(b.String(), "WARN ×3, el último 1970-01-01 00:00:00: no se pudo leer") {
		t.Errorf("con servidor:\n%s", b.String())
	}
	b.Reset()
	diagnosticoRegistro(enTerminal(), &b, nil, false)
	if !strings.Contains(b.String(), "desde la terminal no se ven") {
		t.Errorf("sin servidor:\n%s", b.String())
	}
}
