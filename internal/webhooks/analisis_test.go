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

// «Empeora» tampoco va en el comodín y pide poder entrar cambios.
func TestAnalisisEmpeoraHayQueMarcarlo(t *testing.T) {
	if webhooks.Matches([]string{webhooks.Wildcard}, webhooks.AnalysisRegression) || !webhooks.NeedsLand(webhooks.AnalysisRegression) {
		t.Error("analysis.regression se recibe solo si se marca y con project.land")
	}
	if !webhooks.Matches([]string{webhooks.AnalysisRegression}, webhooks.AnalysisRegression) {
		t.Error("marcado debe llegar")
	}
}
