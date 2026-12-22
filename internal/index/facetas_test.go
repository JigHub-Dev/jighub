package index_test

import (
	"errors"
	"reflect"
	"testing"

	"jighub/internal/community"
	"jighub/internal/index"
)

const mitDeEjemplo = `MIT License

Copyright (c) 2026 Ana Perez

Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"), to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
`

func lee(texto string) func(string) ([]byte, error) {
	return func(string) ([]byte, error) { return []byte(texto), nil }
}

func TestComputeFacetsLenguajesYLicenciaExacta(t *testing.T) {
	files := []community.FileSize{
		{Path: "main.go", Size: 9000},
		{Path: "internal/a.go", Size: 9000},
		{Path: "web/app.ts", Size: 4000},
		{Path: "scripts/suelto.py", Size: 100}, // pesa menos del 10 %: no cuenta
		{Path: "LICENSE", Size: 1100},
		{Path: "docs/LICENSE", Size: 50}, // solo se mira la raíz
	}
	got, err := index.ComputeFacets(files, lee(mitDeEjemplo))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Go", "TypeScript"}; !reflect.DeepEqual(got.Languages, want) {
		t.Errorf("lenguajes = %v, quiero %v", got.Languages, want)
	}
	if got.License != "MIT" {
		t.Errorf("licencia = %q, quiero MIT", got.License)
	}
}

func TestComputeFacetsLicenciaOtraYSinLicencia(t *testing.T) {
	files := []community.FileSize{{Path: "lib.rs", Size: 500}, {Path: "LICENSE.md", Size: 30}}
	got, err := index.ComputeFacets(files, lee("Todos los derechos reservados. Prohibido copiar o redistribuir este código."))
	if err != nil || got.License != index.LicenseOther {
		t.Fatalf("licencia propia: %q, %v; quiero %q", got.License, err, index.LicenseOther)
	}
	got, err = index.ComputeFacets(files, lee("   \n"))
	if err != nil || got.License != index.LicenseNone {
		t.Fatalf("licencia vacía: %q, %v; quiero sin licencia", got.License, err)
	}
	got, err = index.ComputeFacets(files[:1], func(string) ([]byte, error) { t.Fatal("no hay archivo de licencia que leer"); return nil, nil })
	if err != nil || got.License != index.LicenseNone || !reflect.DeepEqual(got.Languages, []string{"Rust"}) {
		t.Fatalf("sin archivo de licencia: %+v, %v", got, err)
	}
}

func TestComputeFacetsLicenciaDemasiadoGrandeNoSeLee(t *testing.T) {
	files := []community.FileSize{{Path: "main.go", Size: 500}, {Path: "LICENSE", Size: 1 << 20}}
	got, err := index.ComputeFacets(files, func(string) ([]byte, error) { return nil, errors.New("LICENSE pesa demasiado") })
	if err != nil || got.License != index.LicenseOther || !reflect.DeepEqual(got.Languages, []string{"Go"}) {
		t.Fatalf("licencia enorme: %+v, %v", got, err)
	}
}

func TestComputeFacetsFalloAlLeerLaLicencia(t *testing.T) {
	boom := errors.New("jigd no responde")
	_, err := index.ComputeFacets([]community.FileSize{{Path: "LICENSE", Size: 10}}, func(string) ([]byte, error) { return nil, boom })
	if !errors.Is(err, boom) {
		t.Fatalf("el error de lectura debe subir tal cual para reintentar; llegó %v", err)
	}
}
