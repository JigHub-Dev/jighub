package issues

import (
	"errors"
	"testing"

	"jighub/internal/labels"
)

func TestTituloSinNadaQueSeVea(t *testing.T) {
	for _, title := range []string{"\u200b\u200b", " \u200e\u2060\ufeff ", "\u3164", "\u0301"} {
		if _, err := cleanTitle(title); !errors.Is(err, ErrTitle) {
			t.Errorf("%+q: %v", title, err)
		}
	}
	for _, title := range []string{"a", "7", "#", "\U0001F41B", "\u4fee", "fallo\u200b"} {
		if _, err := cleanTitle(title); err != nil {
			t.Errorf("%+q: %v", title, err)
		}
	}
}

func TestNombresSinNadaQueSeVea(t *testing.T) {
	blank := "\u200b\u2060"
	if labels.ValidName(blank) || !labels.ValidName("bug") || !labels.ValidName("\U0001F41B") {
		t.Error("etiqueta: solo vale un nombre con algo que se vea")
	}
	if _, _, _, err := (MilestoneInput{Title: blank}).clean(); !errors.Is(err, ErrMilestoneTit) {
		t.Errorf("hito invisible: %v", err)
	}
}
