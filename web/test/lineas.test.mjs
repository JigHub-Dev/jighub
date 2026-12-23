import test from 'node:test'
import assert from 'node:assert/strict'
import { cita } from '../src/js/lineas.js'

const aqui = 'https://jighub.test'

test('un enlace permanente a líneas pide su trozo', () => {
  assert.equal(cita(`${aqui}/e/p/archivo/@12/src/a.go#L3-L9`, aqui), '/e/p/lineas/@12/src/a.go?l=3-9')
  assert.equal(cita(`${aqui}/e/p/archivo/rama@4/a%20b.go#L7`, aqui), '/e/p/lineas/rama@4/a%20b.go?l=7')
})

test('lo demás se queda en enlace', () => {
  for (const h of [
    'https://otro.test/e/p/archivo/@12/a.go#L3', // otro sitio
    `${aqui}/e/p/archivo/a.go#L3`, // sin @N fijo
    `${aqui}/e/p/archivo/@12/a.go`, // sin líneas
    `${aqui}/e/p/archivo/@12/a.go?fuente=1#L3`,
    `${aqui}/e/p/crudo/@12/a.go#L3`,
    `${aqui}/e/p/archivo/@12/../../../ajustes#L3`, // los puntos se resuelven antes de mirar la ruta
    'no es una dirección',
  ]) {
    assert.equal(cita(h, aqui), null, h)
  }
})

test('una dirección hostil no pide nada fuera de las líneas de este sitio', () => {
  for (const h of [
    'javascript:alert(1)//archivo/@1/x#L1',
    'https://jighub.test.evil/e/p/archivo/@1/x#L1',
    'https://jighub.test@evil/e/p/archivo/@1/x#L1',
    `${aqui}//evil/archivo/@1/x#L1`,
    `${aqui}/e/p/archivo/@1/%2e%2e/%2e%2e/%2e%2e/ajustes#L1`,
    `${aqui}/e/p/archivo/@1/x#L1"><img src=x>`,
  ]) {
    assert.equal(cita(h, aqui), null, h)
  }
  assert.equal(cita(`${aqui}/e/p/archivo/@1/x%3Fq=1%23#L1`, aqui), '/e/p/lineas/@1/x%3Fq=1%23?l=1')
})
