// Plantillas para empezar un LICENSE o un .gitignore desde el editor. Los textos de licencia son los de SPDX, sin cambiar una
// palabra: internal/community/files.go (DetectLicense) los reconoce por sus frases.
import { tx } from '../js/idioma.js'
import { reemplaza } from './teclas.js'

const SIN_GARANTIA = `THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
`

const mit = (ano) => `MIT License

Copyright (c) ${ano} ${tx('[copyright holder name]', '[nombre del titular]')}

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

${SIN_GARANTIA}`

const isc = (ano) => `ISC License

Copyright (c) ${ano} ${tx('[copyright holder name]', '[nombre del titular]')}

Permission to use, copy, modify, and/or distribute this software for any
purpose with or without fee is hereby granted, provided that the above
copyright notice and this permission notice appear in all copies.

THE SOFTWARE IS PROVIDED "AS IS" AND THE AUTHOR DISCLAIMS ALL WARRANTIES WITH
REGARD TO THIS SOFTWARE INCLUDING ALL IMPLIED WARRANTIES OF MERCHANTABILITY
AND FITNESS. IN NO EVENT SHALL THE AUTHOR BE LIABLE FOR ANY SPECIAL, DIRECT,
INDIRECT, OR CONSEQUENTIAL DAMAGES OR ANY DAMAGES WHATSOEVER RESULTING FROM
LOSS OF USE, DATA OR PROFITS, WHETHER IN AN ACTION OF CONTRACT, NEGLIGENCE OR
OTHER TORTIOUS ACTION, ARISING OUT OF OR IN CONNECTION WITH THE USE OR
PERFORMANCE OF THIS SOFTWARE.
`

const bsd = (ano, clausulas) => `BSD ${clausulas}-Clause License

Copyright (c) ${ano}, ${tx('[copyright holder name]', '[nombre del titular]')}

Redistribution and use in source and binary forms, with or without
modification, are permitted provided that the following conditions are met:

1. Redistributions of source code must retain the above copyright notice, this
   list of conditions and the following disclaimer.

2. Redistributions in binary form must reproduce the above copyright notice,
   this list of conditions and the following disclaimer in the documentation
   and/or other materials provided with the distribution.
${
  clausulas === 3
    ? `
3. Neither the name of the copyright holder nor the names of its
   contributors may be used to endorse or promote products derived from
   this software without specific prior written permission.
`
    : ''
}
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
`

const LICENCIAS = [
  ['MIT', mit],
  ['ISC', isc],
  [tx('BSD 2-Clause', 'BSD de 2 cláusulas'), (a) => bsd(a, 2)],
  [tx('BSD 3-Clause', 'BSD de 3 cláusulas'), (a) => bsd(a, 3)],
]

// Lo que no debe entrar en el proyecto, por lenguaje. Claves y contraseñas van en todas.
const SECRETOS = `\n${tx('# Keys and passwords', '# Claves y contraseñas')}\n.env\n.env.*\n!.env.example\n*.pem\n*.key\n`
const COMUN = `\n${tx('# System and editor files', '# Del sistema y del editor')}\n.DS_Store\nThumbs.db\n.idea/\n.vscode/\n*.swp\n`
const IGNORADOS = [
  ['Go', '# Go\n/bin/\n*.exe\n*.test\n*.out\ncoverage.*\n'],
  ['Node', '# Node\nnode_modules/\ndist/\nbuild/\ncoverage/\n*.log\n.npm/\n'],
  ['Python', '# Python\n__pycache__/\n*.py[cod]\n.venv/\nvenv/\n*.egg-info/\ndist/\nbuild/\n.pytest_cache/\n.ipynb_checkpoints/\n'],
  ['Rust', '# Rust\ntarget/\n'],
  ['Java', '# Java\n*.class\n*.jar\ntarget/\nbuild/\n.gradle/\n'],
  [tx('Just the common ones', 'Solo lo común'), ''],
]

// plantillasPara son [{nombre, texto}] para la ruta; ninguna si el archivo no es de los que tienen.
export function plantillasPara(ruta, ano = new Date().getFullYear()) {
  const nombre = ruta.trim().split('/').pop().toLowerCase()
  if (/^(license|licence|copying)(\.(md|txt))?$/.test(nombre)) return LICENCIAS.map(([n, texto]) => ({ nombre: n, texto: texto(ano) }))
  if (nombre === '.gitignore' || nombre === '.jigignore') return IGNORADOS.map(([n, texto]) => ({ nombre: n, texto: (texto + SECRETOS + COMUN).replace(/^\n/, '') }))
  return []
}

// montaPlantillas ofrece la lista encima del cuadro mientras esté vacío (o con la plantilla recién puesta, para cambiarla).
export function montaPlantillas(ta, ruta, signal) {
  const campo = ta.closest('.campo')
  if (!campo) return
  const caja = document.createElement('div')
  caja.className = 'campo ed-plantilla'
  const etiqueta = document.createElement('label')
  etiqueta.htmlFor = 'ed-plantilla'
  etiqueta.textContent = tx('Start from a template', 'Empezar con una plantilla')
  const lista = document.createElement('select')
  lista.id = 'ed-plantilla'
  lista.className = 'entrada'
  caja.append(etiqueta, lista)
  campo.before(caja)
  let puestas = []
  let puesto = ''
  let para = null
  const pinta = () => {
    if (ruta.value !== para) {
      para = ruta.value
      puestas = plantillasPara(para)
      lista.replaceChildren(
        ...[tx('Choose one…', 'Elige una…'), ...puestas.map((p) => p.nombre)].map((n, i) => {
          const o = document.createElement('option')
          o.value = i ? String(i - 1) : ''
          o.textContent = n
          return o
        }),
      )
    }
    caja.hidden = !puestas.length || (!!ta.value.trim() && ta.value !== puesto)
  }
  lista.addEventListener(
    'change',
    () => {
      const p = puestas[Number(lista.value)]
      if (!lista.value || !p || (ta.value.trim() && ta.value !== puesto)) return
      puesto = p.texto
      ta.focus()
      ta.select()
      reemplaza(ta, puesto)
      lista.focus()
    },
    { signal },
  )
  for (const n of [ruta, ta]) n.addEventListener('input', pinta, { signal })
  signal.addEventListener('abort', () => caja.remove())
  pinta()
}
