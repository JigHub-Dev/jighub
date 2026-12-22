package config

import (
	"strings"
	"testing"
)

func TestLoMalEscritoImpideArrancar(t *testing.T) {
	t.Setenv("HOME", "/home/x")
	for key, value := range map[string]string{
		"JIGHUB_OWNER_STORAGE_MB":   "5GB",
		"JIGHUB_LABELS_PER_HOUR":    "300 # al día",
		"JIGHUB_AGENTS_PER_DAY":     "-1",
		"JIGHUB_MAX_DOWNLOADS":      "cuatro",
		"JIGHUB_REQUIRE_DPOP":       "si",
		"JIGHUB_DB_MAX_CONNS":       "0",
		"JIGHUB_LOG_FORMAT":         "jsn",
		"JIGHUB_POLL_EVERY":         "0s",
		"JIGHUB_MAIL_DAILY_LIMIT":   "60/dia",
		"JIGHUB_SYNC_ALL_PROJECTS":  "no",
		"JIGHUB_IMPORT_ALLOW_HTTP":  "off",
		"JIGHUB_MAIL_GROUP_MINUTES": "10m",
	} {
		t.Run(key, func(t *testing.T) {
			t.Setenv(key, value)
			if _, err := FromEnv(); err == nil || !strings.Contains(err.Error(), key) {
				t.Fatalf("%s=%q tenía que impedir el arranque: %v", key, value, err)
			}
		})
	}
	// Vacía es «sin fijar», y un error anterior no queda pegado.
	t.Setenv("JIGHUB_OWNER_STORAGE_MB", "")
	if _, err := FromEnv(); err != nil {
		t.Fatal(err)
	}
}
