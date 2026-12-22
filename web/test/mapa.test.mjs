import assert from 'node:assert/strict'
import test from 'node:test'

import { ALEJA_MAX, ACERCA_MAX, acercar, encuadrar } from '../src/islands/mapa.js'

const base = [0, 0, 1000, 500]

test('acercar deja quieto el punto bajo el puntero', () => {
  const v = acercar(base, base, 0.5, 200, 100)
  assert.deepEqual(v, [100, 50, 500, 250])
})

test('acercar no pasa de los topes', () => {
  assert.equal(acercar(base, base, 1e-9)[2], base[2] / ACERCA_MAX)
  assert.equal(acercar(base, base, 1e9)[2], base[2] * ALEJA_MAX)
})

test('encuadrar centra la caja; un punto no acerca hasta el infinito', () => {
  const v = encuadrar(base, { x: 300, y: 200, width: 0, height: 0 })
  assert.equal(v[0] + v[2] / 2, 300)
  assert.equal(v[1] + v[3] / 2, 200)
  assert.equal(v[2], 50)
})
