import test from 'node:test'
import assert from 'node:assert/strict'
import { sangrias } from '../src/js/plegado.js'
import { ambitoDe, finDe } from '../src/js/cabecera-fija.js'

const prepara = (codigo) => {
  const textos = codigo.split('\n')
  const niveles = sangrias(textos.map((t) => ({ texto: t, pintado: '', arranca: false, comentario: false })))
  return (i) => finDe(niveles, textos, i)
}

test('una función acaba en su llave, aunque la firma vaya partida', () => {
  const fin = prepara(['func a(', '\tx int,', ') error {', 'salida:', '\ty()', '', '\tz()', '}', '', 'var b = 1'].join('\n'))
  assert.equal(fin(0), 7)
})

test('por sangría, acaba antes de lo siguiente del mismo nivel', () => {
  const fin = prepara(['class A:', '    def b(self):', '        pass', '', '    def c(self):', '        pass', '', 'x = 1'].join('\n'))
  assert.equal(fin(0), 5)
  assert.equal(fin(1), 2)
  assert.equal(fin(4), 5)
})

test('manda lo más interior que contiene la línea y empezó más arriba', () => {
  const fin = prepara(['class A:', '    def b(self):', '        pass', '    y = 2', 'x = 1'].join('\n'))
  assert.equal(ambitoDe([0, 1], fin, 2), 1)
  assert.equal(ambitoDe([0, 1], fin, 3), 0)
  assert.equal(ambitoDe([0, 1], fin, 0), -1)
  assert.equal(ambitoDe([0, 1], fin, 4), -1)
})
