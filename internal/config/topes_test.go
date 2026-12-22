package config

import (
	"strings"
	"testing"
)

func TestTopeDeCuentasEnLaConfiguracion(t *testing.T) {
	t.Setenv("HOME", "/home/x")
	for value, want := range map[string]int{"": 0, "0": 0, "25": 25} {
		t.Setenv("JIGHUB_MAX_ACCOUNTS", value)
		if c, err := FromEnv(); err != nil || c.MaxAccounts != want {
			t.Errorf("%q: %d, %v", value, c.MaxAccounts, err)
		}
	}
	for _, value := range []string{"muchas", "-1"} {
		t.Setenv("JIGHUB_MAX_ACCOUNTS", value)
		if _, err := FromEnv(); err == nil || !strings.Contains(err.Error(), "JIGHUB_MAX_ACCOUNTS") {
			t.Errorf("%q tenía que impedir el arranque: %v", value, err)
		}
	}
}
