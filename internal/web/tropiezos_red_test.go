package web

import (
	"testing"

	"jighub/internal/jigd"
)

// Con el alcance de un proyecto jig solo marca el tropiezo que se da entero en él (`@201`).
func TestCutBeyondTheProject(t *testing.T) {
	for _, c := range []struct {
		name     string
		projects map[string]int
		Count    int `json:"-"`
		network  bool
		want     bool
	}{
		{"solo de este", map[string]int{"a": 3}, 3, true, false},
		{"de dos", map[string]int{"a": 2, "b": 1}, 3, true, true},
		{"con veces sin proyecto", map[string]int{"a": 2}, 3, true, true},
		{"por el socket no hay alcances", map[string]int{"a": 2, "b": 1}, 3, false, false},
	} {
		if got := cutBeyond(jigd.Cut{Projects: c.projects, Count: c.Count}, "a", c.network); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}
