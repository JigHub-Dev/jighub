import test from 'node:test'
import assert from 'node:assert/strict'
import { destinoCodigo } from '../src/js/a-codigo.js'

const codigo = '/e/p/archivo/@12/README.md?fuente=1'

test('una línea de un documento se abre como código', () => {
  assert.equal(destinoCodigo('#L7', false, codigo), `${codigo}#L7`)
  assert.equal(destinoCodigo('#L3-L9', false, codigo), `${codigo}#L3-L9`)
})

test('lo demás se queda donde está', () => {
  assert.equal(destinoCodigo('#L7', true, codigo), '') // ya hay líneas
  assert.equal(destinoCodigo('#instalar', false, codigo), '') // un apartado del documento
  assert.equal(destinoCodigo('', false, codigo), '')
  assert.equal(destinoCodigo('#L7', false, undefined), '') // sin vista de código
})
