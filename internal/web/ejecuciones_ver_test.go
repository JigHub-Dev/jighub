package web

import (
	"jighub/internal/web/vistas/vcodigo"
	"strings"
	"testing"
)

func TestPeekDeUnArchivoDeEjecucion(t *testing.T) {
	vm, image := peekFile([]byte("\x1b[31mmal\x1b[0m <script>alert(1)</script>\n"), 40)
	if image != "" || vm.Reason != "" || strings.Contains(vm.Text, "<script") || !strings.Contains(vm.Text, "mal") {
		t.Errorf("texto: %+v", vm)
	}
	if _, image = peekFile([]byte("\x89PNG\r\n\x1a\n0000"), 12); image != "image/png" {
		t.Errorf("imagen: %q", image)
	}
	if vm, _ = peekFile([]byte("a\x00b"), 3); vm.Reason == "" {
		t.Error("un binario no se ve")
	}
	if vm, _ = peekFile([]byte("<svg xmlns='http://www.w3.org/2000/svg'/>"), 40); vm.Image != "" || strings.Contains(vm.Text, "<svg") {
		t.Errorf("un SVG es texto: %+v", vm)
	}
	if vm, _ = peekFile([]byte(`<testsuite><testcase name="a"/></testsuite>`), 40); vm.Report == nil || vm.Report.Tests != 1 {
		t.Errorf("junit: %+v", vm)
	}
	if !vcodigo.CanPeek("captura.PNG", 5<<20) || !vcodigo.CanPeek("todo.zip", 10) || vcodigo.CanPeek("programa.exe", 10) || vcodigo.CanPeek("enorme.log", 2<<20) {
		t.Error("canPeek")
	}
}

func TestPeekDeInformes(t *testing.T) {
	sarif := `{"version":"2.1.0","runs":[{"tool":{"driver":{"name":"lint"}},"results":[{"ruleId":"r1","level":"error","message":{"text":"mal"},"locations":[{"physicalLocation":{"artifactLocation":{"uri":"a/b.go"},"region":{"startLine":3}}}]}]}]}`
	vm, _ := peekFile([]byte(sarif), int64(len(sarif)))
	if vm.SARIF == nil || vm.SARIF.Total != 1 || vm.SARIF.Rows[0].Path != "a/b.go" || vm.SARIF.Rows[0].Line != 3 {
		t.Errorf("sarif: %+v", vm.SARIF)
	}
	lcov := "SF:a.js\nDA:1,3\nDA:2,0\nend_of_record\n"
	vm, _ = peekFile([]byte(lcov), int64(len(lcov)))
	if vm.Coverage == nil || vm.Coverage.Total != 2 || vm.Coverage.Covered != 1 || vm.Text == "" {
		t.Errorf("cobertura: %+v", vm.Coverage)
	}
	if got := vcodigo.CoveragePercent(1, 3); got != "33,3 %" {
		t.Error(got)
	}
}
