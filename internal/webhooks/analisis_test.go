package webhooks_test

import (
	"testing"

	"jighub/internal/webhooks"
)

func TestElComodinNoIncluyeLosQueHayQueMarcar(t *testing.T) {
	if webhooks.Matches([]string{webhooks.Wildcard}, webhooks.AnalysisSecurity) {
		t.Error("«*» no debe incluir analysis.security")
	}
	if !webhooks.Matches([]string{webhooks.Wildcard, webhooks.AnalysisSecurity}, webhooks.AnalysisSecurity) {
		t.Error("marcado junto al comodín sí se recibe")
	}
	if !webhooks.Matches([]string{webhooks.Wildcard}, webhooks.LandCreated) {
		t.Error("el comodín sigue incluyendo lo demás")
	}
	if webhooks.Matches(webhooks.ExceptionTypes(), webhooks.AnalysisSecurity) {
		t.Error("los chats no lo reciben sin marcarlo")
	}
}
