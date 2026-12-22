package config

import (
	"encoding/base64"
	"strings"
	"testing"
)

// cloudEnv pone una configuración de cloud válida; cada caso rompe una cosa.
func cloudEnv(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", "/home/x")
	for k, v := range map[string]string{
		"JIGHUB_MODE":         "cloud",
		"JIGHUB_BASE_URL":     "https://jighub.example.com",
		"JIGHUB_DATABASE_URL": "postgres://jighub_app:x@db:5432/jighub",
		"JIGHUB_SECRET_KEY":   base64.StdEncoding.EncodeToString(make([]byte, 32)),
	} {
		t.Setenv(k, v)
	}
	for _, k := range []string{"JIGHUB_DEV", "JIGHUB_SIGNUP", "JIGHUB_SMTP_ADDR", "JIGHUB_SMTP_FROM", "JIGHUB_SYNC_ALL_PROJECTS", "JIGHUB_OPEN_ORG_CREATION", "JIGHUB_WEBHOOKS_ALLOW_PRIVATE",
		"JIGHUB_SSO_ALLOW_PRIVATE", "JIGHUB_IMPORT_ALLOW_PRIVATE", "JIGHUB_IMPORT_ALLOW_HTTP", "JIGHUB_GITHUB_CLIENT_ID", "JIGHUB_GITHUB_CLIENT_SECRET",
		"JIGHUB_GOOGLE_CLIENT_ID", "JIGHUB_GOOGLE_CLIENT_SECRET", "JIGHUB_API_ORG_PER_MINUTE"} {
		t.Setenv(k, "")
	}
}

func TestCloudValid(t *testing.T) {
	cloudEnv(t)
	c, err := FromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if c.Mode != ModeCloud || c.SyncAll || !c.OpenOrgs || c.APIOrgPerMinute != defaultAPIOrgPerMinute {
		t.Fatalf("valores por defecto de cloud inesperados: %+v", c)
	}
	t.Setenv("JIGHUB_SIGNUP", "open")
	t.Setenv("JIGHUB_GITHUB_CLIENT_ID", "id")
	t.Setenv("JIGHUB_GITHUB_CLIENT_SECRET", "secreto")
	if _, err := FromEnv(); err != nil {
		t.Fatal(err)
	}
	t.Setenv("JIGHUB_DEV", "1")
	t.Setenv("JIGHUB_BASE_URL", "http://localhost:8080")
	if _, err := FromEnv(); err != nil {
		t.Fatalf("desarrollo en localhost: %v", err)
	}
}

func TestCloudInvalid(t *testing.T) {
	for _, tc := range []struct{ name, key, value, want string }{
		{"base de desarrollo", "JIGHUB_DATABASE_URL", "", "JIGHUB_DATABASE_URL"},
		{"sin clave maestra", "JIGHUB_SECRET_KEY", "", "JIGHUB_SECRET_KEY"},
		{"clave corta", "JIGHUB_SECRET_KEY", "YWJj", "JIGHUB_SECRET_KEY"},
		{"http", "JIGHUB_BASE_URL", "http://jighub.example.com", "https"},
		{"dev fuera de localhost", "JIGHUB_DEV", "1", "JIGHUB_DEV"},
		{"sincronizar todo", "JIGHUB_SYNC_ALL_PROJECTS", "true", "JIGHUB_SYNC_ALL_PROJECTS"},
		{"registro abierto sin proveedor", "JIGHUB_SIGNUP", "open", "JIGHUB_SIGNUP"},
		{"webhooks a la red interna", "JIGHUB_WEBHOOKS_ALLOW_PRIVATE", "1", "JIGHUB_WEBHOOKS_ALLOW_PRIVATE"},
		{"sso a la red interna", "JIGHUB_SSO_ALLOW_PRIVATE", "1", "JIGHUB_SSO_ALLOW_PRIVATE"},
		{"importar de la red interna", "JIGHUB_IMPORT_ALLOW_PRIVATE", "1", "JIGHUB_IMPORT_ALLOW_PRIVATE"},
		{"importar por http", "JIGHUB_IMPORT_ALLOW_HTTP", "1", "JIGHUB_IMPORT_ALLOW_HTTP"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cloudEnv(t)
			t.Setenv(tc.key, tc.value)
			if _, err := FromEnv(); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("se esperaba un error sobre %s: %v", tc.want, err)
			}
		})
	}
}
