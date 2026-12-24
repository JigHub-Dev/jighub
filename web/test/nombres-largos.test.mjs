// En un teléfono, un nombre largo de agente se parte en vez de cortar el panel por la derecha. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'

const css = fs.readFileSync(new URL('../src/css/vivo.css', import.meta.url), 'utf8')

test('la lista de agentes no se ensancha con un nombre largo y el nombre se lee entero', () => {
  assert.match(css, /\.lista-agentes \{[^}]*grid-template-columns: minmax\(0, 1fr\)/)
  assert.match(css, /\.agente-fila \.agente > span:last-child \{[^}]*white-space: normal; overflow-wrap: anywhere/)
})
