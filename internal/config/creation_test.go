package config

import (
	"strings"
	"testing"
)

func TestCrearProyectosSoloValoresConocidos(t *testing.T) {
	t.Setenv("HOME", "/home/x")
	for value, want := range map[string]string{"": "all", "all": "all", "admin": "admin"} {
		t.Setenv("JIGHUB_PROJECT_CREATION", value)
		if c, err := FromEnv(); err != nil || c.ProjectCreation != want {
			t.Errorf("%q: %q, %v", value, c.ProjectCreation, err)
		}
	}
	t.Setenv("JIGHUB_PROJECT_CREATION", "Admin")
	if _, err := FromEnv(); err == nil || !strings.Contains(err.Error(), "JIGHUB_PROJECT_CREATION") {
		t.Errorf("un valor desconocido tenía que impedir el arranque: %v", err)
	}
}
