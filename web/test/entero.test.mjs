// El archivo entero sobre las filas del diff. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { K } from '../src/js/dos-columnas.js'
import { MAX_BYTES, MAX_ENTERO, entero, lineasDe, traeLineas } from '../src/js/entero.js'
import { rango } from '../src/js/rango.js'

const raw = [[K.hunk, 3, 3, '', 2], [K.ctx, 3, 3, 'c', 1], [K.del, 4, 0, 'x', 2], [K.add, 0, 4, 'd', 3], [K.add, 0, 5, 'e', 4]]

test('rellena antes y después del bloque con los números de cada lado', () => {
  const out = entero(raw, lineasDe('a\nb\nc\nd\ne\nf\n'))
  assert.deepEqual(out.map((r) => [r[0], r[1], r[2]]), [
    [K.ctx, 1, 1], [K.ctx, 2, 2], [K.hunk, 3, 3], [K.ctx, 3, 3], [K.del, 4, 0], [K.add, 0, 4], [K.add, 0, 5], [K.ctx, 5, 6],
  ])
  assert.equal(out[2][4], 0)
})

test('un rango no sale del diff hacia las líneas añadidas para verlo entero', () => {
  const out = entero(raw, ['a', 'b', 'c', 'd', 'e', 'f'])
  const [antes, dentro, despues] = [out[0], out[3], out[7]]
  assert.equal(rango(out, antes, antes), null)
  assert.equal(rango(out, dentro, despues, 'n').hasta, 5)
})

const contesta = (cuerpo, init) => async (url, opciones) => {
  assert.equal(opciones.redirect, 'error') // la página de entrar no es el archivo
  return new Response(cuerpo, init)
}

test('trae las líneas y no se traga un archivo enorme, diga o no su tamaño', async () => {
  assert.deepEqual(await traeLineas('/x', contesta('<script>a</script>\nñ\n')), ['<script>a</script>', 'ñ'])
  await assert.rejects(traeLineas('/x', contesta('no', { status: 404 })), /404/)
  assert.equal(await traeLineas('/x', contesta('a\n'.repeat(MAX_ENTERO + 1))), null)
  let cortado = false
  let trozos = 0
  const sinFin = new ReadableStream({
    pull: (c) => void (trozos++, c.enqueue(new Uint8Array(64 * 1024).fill(97))),
    cancel: () => void (cortado = true),
  })
  assert.equal(await traeLineas('/x', contesta(sinFin)), null) // una sola línea que no acaba
  assert.ok(cortado)
  assert.ok(trozos <= MAX_BYTES / (64 * 1024) + 3)
})
