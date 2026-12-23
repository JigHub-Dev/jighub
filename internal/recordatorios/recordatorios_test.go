package recordatorios_test

import (
	"testing"
	"time"

	"jighub/internal/recordatorios"
)

func TestWhen(t *testing.T) {
	now := time.Date(2026, 12, 22, 23, 0, 0, 0, time.Local)
	at, err := recordatorios.When("2026-12-28", now)
	if err != nil || at.Day() != 28 || at.Hour() != 9 {
		t.Fatalf("un día es a las 9: %v %v", at, err)
	}
	if _, err := recordatorios.When("manana", now); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "luego", "2026-12-01", "2030-01-01"} {
		if _, err := recordatorios.When(bad, now); err == nil {
			t.Fatalf("%q no vale", bad)
		}
	}
}
