package onboarding

import (
	"context"
	"fmt"
	"strings"

	"jighub/internal/idioma"
	"jighub/internal/textos"
)

// Lang es el lenguaje que decide el `jig.toml` y el `.gitignore` sugeridos.
type Lang string

// Lenguajes que sabemos sugerir. LangOther deja un `jig.toml` con los comandos comentados.
const (
	LangGo     Lang = "go"
	LangRust   Lang = "rust"
	LangNode   Lang = "node"
	LangPython Lang = "python"
	LangOther  Lang = "otro"
)

var langLabels = map[Lang]string{LangGo: "Go", LangRust: "Rust", LangNode: textos.EntregaCLenguajeNode.En(idioma.ES), LangPython: "Python", LangOther: textos.EntregaCLenguajeOtro.En(idioma.ES)}

// LangLabel es el nombre legible de un lenguaje.
func LangLabel(l Lang) string {
	if s, ok := langLabels[l]; ok {
		return s
	}
	return langLabels[LangOther]
}

// LangLabelIn es LangLabel en el idioma de ctx, para la web.
func LangLabelIn(ctx context.Context, l Lang) string {
	switch l {
	case LangGo, LangRust, LangPython:
		return LangLabel(l)
	case LangNode:
		return textos.EntregaCLenguajeNode.T(ctx)
	}
	return textos.EntregaCLenguajeOtro.T(ctx)
}

// DetectLang adivina el lenguaje por los archivos de la raíz de un repositorio.
func DetectLang(rootFiles []string) Lang {
	has := map[string]bool{}
	for _, f := range rootFiles {
		has[f] = true
	}
	switch {
	case has["go.mod"]:
		return LangGo
	case has["Cargo.toml"]:
		return LangRust
	case has["package.json"]:
		return LangNode
	case has["pyproject.toml"] || has["requirements.txt"] || has["setup.py"] || has["Pipfile"]:
		return LangPython
	}
	return LangOther
}

type langSpec struct{ check, test string }

var specs = map[Lang]langSpec{
	LangGo:     {check: "go build ./... && go vet ./...", test: "go test ./..."},
	LangRust:   {check: "cargo check --workspace --all-targets", test: "cargo test --workspace"},
	LangNode:   {check: "npm run --if-present build", test: "npm run --if-present test"},
	LangPython: {check: "python3 -m compileall -q .", test: "python3 -m pytest -q"},
}

// JigToml es el `jig.toml` inicial sugerido: `check` es la prueba barata que corre cada `jig land` y `[verify]` la batería que corre el
// servidor después de entrar, en segundo plano. Sin lenguaje conocido deja los comandos comentados para que el equipo ponga los suyos.
func JigToml(l Lang) string {
	sp, ok := specs[l]
	return jigToml(sp.check, sp.test, ok)
}

func jigToml(check, test string, ok bool) string {
	sp := langSpec{check, test}
	var b strings.Builder
	b.WriteString("# jig.toml del proyecto. Los comandos corren con la raíz del árbol como carpeta de trabajo.\n") // idioma: no (va a un archivo del proyecto)
	b.WriteString("# Qué significa cada clave: jig help pruebas\n\n[commands]\n")                                  // idioma: no (va a un archivo del proyecto)
	if ok {
		fmt.Fprintf(&b, "# Prueba barata que corre cada `jig land` antes de entrar el cambio: que compile o pase el linter.\ncheck = %q\ncheck_timeout_s = 600\n", sp.check)                                                                  // idioma: no (va a un archivo del proyecto)
		fmt.Fprintf(&b, "# Batería completa. La corre el servidor tras entrar el cambio, no cada agente.\ntest = %q\ntest_timeout_s = 1800\n", sp.test)                                                                                       // idioma: no (va a un archivo del proyecto)
		fmt.Fprintf(&b, "\n# Verificación tras entrar: «unir primero, probar después». Si falla, jig busca al culpable y revierte.\n[verify]\nenabled = true\nmode = \"idle\"\ncommand = %q\ntimeout_s = 1800\nmin_pause_s = 120\n", sp.test) // idioma: no (va a un archivo del proyecto)
	} else {
		b.WriteString("# Prueba barata que corre cada `jig land` antes de entrar el cambio: que compile o pase el linter.\n# check = \"make check\"\n# check_timeout_s = 600\n")                                                               // idioma: no (va a un archivo del proyecto)
		b.WriteString("# Batería completa. La corre el servidor tras entrar el cambio, no cada agente.\n# test = \"make test\"\n# test_timeout_s = 1800\n")                                                                                    // idioma: no (va a un archivo del proyecto)
		b.WriteString("\n# Verificación tras entrar: «unir primero, probar después». Descomenta cuando tengas `test`.\n# [verify]\n# enabled = true\n# mode = \"idle\"\n# command = \"make test\"\n# timeout_s = 1800\n# min_pause_s = 120\n") // idioma: no (va a un archivo del proyecto)
	}
	b.WriteString("\n# Instrucciones para agentes dentro de cada carpeta de trabajo (jig start las instala fuera del tronco).\n[agent_kit]\nenabled = true\nlanguage = \"es\"\n") // idioma: no (va a un archivo del proyecto)
	return b.String()
}

const gitignoreBase = "# Sistema y editores\n.DS_Store\nThumbs.db\n*.swp\n.idea/\n.vscode/\n\n# Secretos: nunca al tronco\n.env\n.env.*\n!.env.example\n" // idioma: no (va a un archivo del proyecto)

var gitignoreByLang = map[Lang]string{
	LangGo:     "\n# Go\n/bin/\n*.test\n*.out\ncoverage.txt\n",
	LangRust:   "\n# Rust\n/target/\n",
	LangNode:   "\n# Node\nnode_modules/\ndist/\nbuild/\n.next/\n*.log\ncoverage/\n",
	LangPython: "\n# Python\n__pycache__/\n*.py[cod]\n.venv/\nvenv/\n.pytest_cache/\n*.egg-info/\ndist/\nbuild/\n",
}

// Gitignore es el `.gitignore` inicial. jig también lo lee, y el espejo git lo conserva.
func Gitignore(l Lang) string { return gitignoreBase + gitignoreByLang[l] }

// License es una licencia que se puede poner al empezar.
type License struct {
	ID    string
	Label string
}

// LabelIn es Label en el idioma de ctx, para el formulario.
func (l License) LabelIn(ctx context.Context) string {
	switch l.ID {
	case "":
		return textos.EntregaCSinLicencia.T(ctx)
	case "bsd-3-clause":
		return textos.EntregaCLicenciaBSD3.T(ctx)
	}
	return l.Label
}

// Licenses son las opciones del formulario; la primera, «ninguna», no escribe archivo.
var Licenses = []License{{"", textos.EntregaCSinLicencia.En(idioma.ES)}, {"mit", "MIT"}, {"apache-2.0", "Apache 2.0"}, {"bsd-3-clause", textos.EntregaCLicenciaBSD3.En(idioma.ES)}, {"isc", "ISC"}}

// LicenseIDs son los identificadores que se pueden pedir.
func LicenseIDs() []string {
	ids := make([]string, 0, len(Licenses))
	for _, l := range Licenses {
		if l.ID != "" {
			ids = append(ids, l.ID)
		}
	}
	return ids
}

// ValidLicense dice si el id es de la lista.
func ValidLicense(id string) bool {
	for _, l := range Licenses {
		if l.ID == id {
			return true
		}
	}
	return false
}

// LicenseText da el texto de la licencia con el titular y el año puestos; vacío para «ninguna».
func LicenseText(id, holder string, year int) string {
	switch id {
	case "mit":
		return fmt.Sprintf(`MIT License

Copyright (c) %d %s

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
`, year, holder)
	case "isc":
		return fmt.Sprintf(`ISC License

Copyright (c) %d %s

Permission to use, copy, modify, and/or distribute this software for any
purpose with or without fee is hereby granted, provided that the above
copyright notice and this permission notice appear in all copies.

THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES WITH
REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF MERCHANTABILITY AND
FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR ANY SPECIAL, DIRECT,
INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES WHATSOEVER RESULTING FROM
LOSS OF USE, DATA OR PROFITS, WHETHER IN AN ACTION OF CONTRACT, NEGLIGENCE OR
OTHER TORTIOUS ACTION, ARISING OUT OF OR IN CONNECTION WITH THE USE OR
PERFORMANCE OF THIS SOFTWARE.
`, year, holder)
	case "bsd-3-clause":
		return fmt.Sprintf(`BSD 3-Clause License

Copyright (c) %d, %s
All rights reserved.

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

1. Redistributions of source code must retain the above copyright notice, this
   list of conditions and the following disclaimer.

2. Redistributions in binary form must reproduce the above copyright notice,
   this list of conditions and the following disclaimer in the documentation
   and/or other materials provided with the distribution.

3. Neither the name of the copyright holder nor the names of its
   contributors may be used to endorse or promote products derived from
   this software without specific prior written permission.

THIS SOFTWARE IS PROVIDED BY THE COPYRIGHT HOLDERS AND CONTRIBUTORS "AS IS"
AND ANY EXPRESS OR IMPLIED WARRANTIES, INCLUDING, BUT NOT LIMITED TO, THE
IMPLIED WARRANTIES OF MERCHANTABILITY AND FITNESS FOR A PARTICULAR PURPOSE ARE
DISCLAIMED. IN NO EVENT SHALL THE COPYRIGHT HOLDER OR CONTRIBUTORS BE LIABLE
FOR ANY DIRECT, INDIRECT, INCIDENTAL, SPECIAL, EXEMPLARY, OR CONSEQUENTIAL
DAMAGES (INCLUDING, BUT NOT LIMITED TO, PROCUREMENT OF SUBSTITUTE GOODS OR
SERVICES; LOSS OF USE, DATA, OR PROFITS; OR BUSINESS INTERRUPTION) HOWEVER
CAUSED AND ON ANY THEORY OF LIABILITY, WHETHER IN CONTRACT, STRICT LIABILITY,
OR TORT (INCLUDING NEGLIGENCE OR OTHERWISE) ARISING IN ANY WAY OUT OF THE USE
OF THIS SOFTWARE, EVEN IF ADVISED OF THE POSSIBILITY OF SUCH DAMAGE.
`, year, holder)
	case "apache-2.0":
		return apache(year, holder)
	}
	return ""
}

func apache(year int, holder string) string {
	return apacheText + fmt.Sprintf(`
   Copyright %d %s

   Licensed under the Apache License, Version 2.0 (the "License");
   you may not use this file except in compliance with the License.
   You may obtain a copy of the License at

       http://www.apache.org/licenses/LICENSE-2.0

   Unless required by applicable law or agreed to in writing, software
   distributed under the License is distributed on an "AS IS" BASIS,
   WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
   See the License for the specific language governing permissions and
   limitations under the License.
`, year, holder)
}

// Initial dice qué archivos lleva un proyecto nuevo.
type Initial struct {
	Readme    bool
	License   string // id de licencia ("" = ninguna)
	Gitignore bool
	JigToml   bool
	Template  string // id de plantilla (ver Templates); "" es la vacía
	Holder    string // titular del copyright
	Year      int
}

// Files arma los archivos iniciales (ruta → contenido). Puede salir vacío: jig admite un proyecto cuyo @1 no tiene archivos.
func (in Initial) Files(n Names, description string) map[string]string {
	tpl, _ := ParseTemplate(in.Template)
	out := tpl.Code(n)
	if in.Readme {
		out["README.md"] = Readme(n, description, tpl, in.JigToml)
	}
	if t := LicenseText(in.License, in.Holder, in.Year); t != "" {
		out["LICENSE"] = t
	}
	if in.Gitignore {
		out[".gitignore"] = tpl.Gitignore()
	}
	if in.JigToml {
		out["jig.toml"] = tpl.JigToml()
	}
	return out
}

// Readme es el README inicial: el nombre, la descripción, cómo trabajar con jig (lo primero que alguien nuevo necesita) y, si la plantilla
// trae código, cómo correrlo y probarlo.
func Readme(n Names, description string, t Template, hasJigToml bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n", n.Title)
	if d := strings.TrimSpace(description); d != "" {
		fmt.Fprintf(&b, "\n%s\n", d)
	}
	say := func(en, es string) {
		if n.En {
			es = en
		}
		b.WriteString(es)
	}
	say("\n## Working on this project\n\nThis project lives in jig, not in git. ", "\n## Trabajar en este proyecto\n\nEste proyecto vive en jig, no en git. ") // idioma: no (va a un archivo del proyecto)
	if n.Cloud {
		say("Each change lands on the trunk as @N, with its reason: open a file on the web and click Edit.\n", "Cada cambio entra al tronco como @N, con su motivo: abre un archivo en la web y pulsa Editar.\n") // idioma: no (va a un archivo del proyecto)
	} else {
		say("The cycle is:\n\n```sh\njig start \"what you are going to do\" --project "+n.Jigd+"   # gives you your own folder\n# edit there\njig land \"why\"                                             # lands as @N\n```\n",
			"El ciclo es:\n\n```sh\njig start \"qué vas a hacer\" --project "+n.Jigd+"   # te da una carpeta propia\n# edita ahí\njig land \"por qué\"                                       # entra como @N\n```\n") // idioma: no (va a un archivo del proyecto)
		if n.Net {
			say("\nFrom another computer the commands carry this installation’s address, and you sign in and get the project first: copy them from “First steps” on the web.\n",
				"\nDesde otra computadora las órdenes llevan la dirección de esta instalación y antes hay que entrar y traer el proyecto: cópialas de «Primeros pasos», en la web.\n") // idioma: no (va a un archivo del proyecto)
		}
	}
	if t.files != nil {
		say("\n## Development\n\nLanguage: "+LangLabel(t.Lang)+". To run and test it:\n\n", "\n## Desarrollo\n\nLenguaje: "+LangLabel(t.Lang)+". Para correrlo y probarlo:\n\n") // idioma: no (va a un archivo del proyecto)
		b.WriteString("```sh\n" + strings.Join(t.dev(n), "\n") + "\n```\n")
		if hasJigToml && !n.Cloud { // en la nube nada promete que se vaya a probar
			say("\nWhat jig runs on each `jig land` (`check`) and the verification afterwards (`[verify]`) are in `jig.toml`.\n", "\nLo que jig corre en cada `jig land` (`check`) y la verificación posterior (`[verify]`) está en `jig.toml`.\n") // idioma: no (va a un archivo del proyecto)
		}
	}
	return b.String()
}
