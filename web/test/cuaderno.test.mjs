// Editar un cuaderno por celdas no reescribe lo que no se tocó. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { MAX_CELDAS, escribeCuaderno, leeCuaderno, mueve, nombreDe, nuevaCelda, partes } from '../src/islands/cuaderno.js'
import { claseVista } from '../src/islands/edicion.js'

globalThis.document = { documentElement: { lang: 'es' } } // lo que se comprueba son los textos en español

// Escrito como lo deja Jupyter, con cosas que JSON.parse + JSON.stringify cambiarían: 1.0, un entero enorme y claves numéricas.
const NB = `{
 "cells": [
  {
   "cell_type": "markdown",
   "id": "aaaa0001",
   "metadata": {"tags": ["x"], "10": 1, "2": 2},
   "source": [
    "# Título\\n",
    "con \\"comillas\\" y ] { \\\\"
   ]
  },
  {
   "cell_type": "code",
   "execution_count": 3,
   "id": "aaaa0002",
   "metadata": {},
   "outputs": [
    {"output_type": "execute_result", "execution_count": 3, "data": {"text/plain": "1.0"}, "metadata": {"n": 1.0, "g": 12345678901234567890}}
   ],
   "source": "print(1)"
  }
 ],
 "metadata": {"kernelspec": {"name": "python3"}},
 "nbformat": 4,
 "nbformat_minor": 5
}
`

const lee = (t) => {
  const r = leeCuaderno(t)
  assert.equal(r.error, undefined)
  return r.doc
}

test('sin cambios, el archivo queda carácter por carácter', () => {
  for (const t of [NB, '\ufeff' + NB, JSON.stringify(JSON.parse(NB)), '{"cells": [], "nbformat": 4, "nbformat_minor": 5}']) assert.equal(escribeCuaderno(lee(t)), t)
})

test('cambiar una celda solo cambia su texto', () => {
  const doc = lee(NB)
  doc.celdas[1].fuente = 'print(2)\nprint(3)'
  const fuera = escribeCuaderno(doc)
  assert.equal(fuera, NB.replace('"source": "print(1)"', '"source": "print(2)\\nprint(3)"'))
  doc.celdas[0].fuente = '# Otro\nfin\n'
  const otra = escribeCuaderno(doc)
  assert.ok(otra.includes('"source": [\n    "# Otro\\n",\n    "fin\\n"\n   ]\n  },'))
  assert.ok(otra.includes('"10": 1, "2": 2') && otra.includes('"n": 1.0, "g": 12345678901234567890'))
  assert.equal(JSON.parse(otra).cells[0].source.join(''), '# Otro\nfin\n')
})

test('deshacer a mano lo escrito devuelve el original', () => {
  const doc = lee(NB)
  const c = doc.celdas[0]
  const antes = c.fuente
  c.fuente = 'x'
  c.fuente = antes
  assert.equal(escribeCuaderno(doc), NB)
})

test('mover conserva cada celda entera y quitar todas deja la lista vacía', () => {
  const doc = lee(NB)
  assert.equal(mueve(doc, 0, -1), false)
  assert.equal(mueve(doc, 1, -1), true)
  const fuera = JSON.parse(escribeCuaderno(doc))
  assert.deepEqual(fuera.cells, JSON.parse(NB).cells.reverse())
  doc.celdas.length = 0
  assert.deepEqual(JSON.parse(escribeCuaderno(doc)).cells, [])
  assert.ok(escribeCuaderno(doc).includes('"cells": [],\n "metadata"'))
})

test('una celda nueva lleva id, las claves de Jupyter y la sangría del archivo', () => {
  const doc = lee(NB)
  const c = nuevaCelda(doc, 'code')
  doc.celdas.splice(1, 0, c)
  c.fuente = 'a = 1'
  const d = JSON.parse(escribeCuaderno(doc))
  assert.equal(d.cells.length, 3)
  assert.deepEqual(Object.keys(d.cells[1]), ['cell_type', 'execution_count', 'id', 'metadata', 'outputs', 'source'])
  assert.match(d.cells[1].id, /^[0-9a-f]{8}$/)
  assert.ok(escribeCuaderno(doc).includes('\n  {\n   "cell_type": "code",\n   "execution_count": null,'))
  assert.ok(escribeCuaderno(doc).includes('"source": [\n    "a = 1"\n   ]'))
})

test('sin archivo todavía se parte de un cuaderno vacío; antes de 4.5 no se inventan ids', () => {
  const doc = lee('  \n')
  doc.celdas.push(nuevaCelda(doc, 'markdown'))
  const d = JSON.parse(escribeCuaderno(doc))
  assert.equal(d.nbformat, 4)
  assert.equal(d.cells[0].cell_type, 'markdown')
  const viejo = lee('{"cells":[],"nbformat":4,"nbformat_minor":2}')
  assert.equal(nuevaCelda(viejo, 'code').id, undefined)
})

test('lo que no se puede editar por celdas dice por qué', () => {
  assert.match(leeCuaderno('{').error, /no es válido/)
  assert.match(leeCuaderno('[1]').error, /No parece/)
  assert.match(leeCuaderno('{"cells": [], "nbformat": 3}').error, /nbformat 4/)
  assert.match(leeCuaderno('{"cells": [1], "nbformat": 4}').error, /no es un objeto/)
  assert.match(leeCuaderno(`{"cells": [${Array(MAX_CELDAS + 1).fill('{}')}], "nbformat": 4}`).error, /hasta 500/)
  assert.equal(lee('{"cells": [{"cell_type": "code", "source": 7}], "nbformat": 4}').celdas[0].fuente, null)
})

test('las líneas de nbformat guardan su salto', () => {
  assert.deepEqual(partes('a\n\nb'), ['a\n', '\n', 'b'])
  assert.deepEqual(partes(''), [])
})

test('qué rutas tienen vista previa', () => {
  assert.deepEqual(['a.MD', 'x/b.csv', 'c.tsv', 'd.geojson', 'e.ipynb', 'f.go', 'g.json', ''].map(claseVista), ['md', 'tabla', 'tabla', 'mapa', 'cuaderno', '', '', ''])
})

test('un cuaderno hostil se lee sin romper el editor', () => {
  // valores que no se pueden convertir a texto ni comparar
  const raro = '{"toString": 1, "valueOf": 1}'
  const t = `{"cells": [{"cell_type": ${raro}, "source": "<img src=x onerror=alert(1)>"}, {"cell_type": "constructor", "source": [1]}, {"cell_type": "__proto__", "source": null, "outputs": "x", "__proto__": 1}], "nbformat": 4, "nbformat_minor": ${raro}}`
  const doc = lee(t)
  assert.deepEqual(doc.celdas.map((c) => c.tipo), ['', 'constructor', '__proto__'])
  assert.deepEqual(doc.celdas.map((c) => c.fuente), ['<img src=x onerror=alert(1)>', null, null])
  assert.deepEqual(doc.celdas.map((c) => nombreDe(c.tipo)), ['Celda', 'Celda', 'Celda'])
  assert.equal(nuevaCelda(doc, 'code').id, undefined)
  assert.equal(escribeCuaderno(doc), t)
  assert.match(leeCuaderno(`{"cells": [], "nbformat": ${raro}}`).error, /No parece/)
})

test('un JSON roto o enorme dice por qué y no se cuelga', () => {
  for (const t of ['{"cells": [', '{"cells": [{"source": "a}], "nbformat": 4}', '\u0000', '['.repeat(100000), '{"cells": null, "nbformat": 4}']) assert.ok(leeCuaderno(t).error, t.slice(0, 40))
  // cuatro megas de salida y llaves dentro de cadenas: se reescribe solo la celda tocada
  const gorda = JSON.stringify('}]\\"'.repeat(1_000_000))
  const t = `{"cells":[{"cell_type":"code","outputs":[{"text":${gorda}}],"source":"a"}],"nbformat":4}`
  const doc = lee(t)
  doc.celdas[0].fuente = 'b'
  assert.equal(escribeCuaderno(doc), t.replace('"source":"a"', '"source":"b"'))
})
