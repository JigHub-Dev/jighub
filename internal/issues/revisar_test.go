package issues

import "testing"

func TestProblemsDeUnaPlantilla(t *testing.T) {
	const dir = ".jighub/ISSUE_TEMPLATE/"
	if p := Problems(dir+"mal.yml", []byte("name: x\n")); len(p) == 0 {
		t.Error("sin body tiene que avisar")
	}
	for _, path := range []string{"otro/mal.yml", dir + "sub/mal.yml", dir + "nota.txt"} {
		if p := Problems(path, []byte("name: x\n")); p != nil {
			t.Errorf("%s: %v", path, p)
		}
	}
	if p := Problems(dir+"bien.md", []byte("texto libre\n")); p != nil {
		t.Errorf("una plantilla de texto vale: %v", p)
	}
}
