package packages

import "testing"

// Lo que decide si dos escrituras son la misma versión o el mismo archivo: un fallo aquí deja publicar otra cosa donde ya
// había una.
func TestPyPINombresDeArchivoYVersiones(t *testing.T) {
	for raw, want := range map[string]string{
		"1.0.0": "1.0.0", "v01.002": "1.2", "1.0-ALPHA.1": "1.0a1", "1.0preview": "1.0rc0", "1.0-1": "1.0.post1",
		"1.0.rev2": "1.0.post2", "1.0dev": "1.0.dev0", "0!2.0": "2.0", "1!2.0": "1!2.0",
		"1.0+local": "", "1.0/../2": "", "latest": "", "1.0 1": "",
	} {
		got, ok := PyPIVersion(raw)
		if got != want || ok != (want != "") || ok && !validPyPIVersion(got) {
			t.Errorf("versión %q: %q %v", raw, got, ok)
		}
	}
	for file, want := range map[string]string{
		"Mi.Paquete-1.0-py3-none-any.whl":          "mi-paquete 1.0 bdist_wheel",
		"mi_paquete-1.0-1-cp312-cp312-linux.whl":   "mi-paquete 1.0 bdist_wheel",
		"mi-paquete-1.0.tar.gz":                    "mi-paquete 1.0 sdist",
		"mi_paquete-1.0-x-py3-none-any.whl":        "", // la compilación empieza por cifra
		"mi_paquete-1.0-py3-none.whl":              "",
		"../mi_paquete-1.0.tar.gz":                 "",
		"mi_paquete-1.0.zip":                       "",
		"mi_paquete-1.0-py3-none-any.whl.metadata": "",
	} {
		f, ok := ParsePyPIFile(file)
		got := ""
		if ok {
			got = f.Name + " " + f.Version + " " + f.Type
		}
		if got != want {
			t.Errorf("archivo %q: %q", file, got)
		}
	}
}
