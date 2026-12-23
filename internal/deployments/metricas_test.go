package deployments_test

import (
	"testing"

	"jighub/internal/deployments"
)

func TestStatsRates(t *testing.T) {
	s := deployments.Stats{Days: 14, Deploys: 3, Failed: 1, Rollbacks: 1}
	if got := s.PerWeek(); got != 1.5 {
		t.Fatalf("por semana: %v", got)
	}
	if got := s.FailureRate(); got != 0.5 {
		t.Fatalf("salió mal: %v", got)
	}
	if (deployments.Stats{}).FailureRate() != 0 || (deployments.Stats{}).PerWeek() != 0 {
		t.Fatal("sin datos es cero")
	}
}
