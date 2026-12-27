// El editor y los demás formularios sin htmx no pierden lo escrito. Se corre con: node --test web/test/
import test from 'node:test'
import assert from 'node:assert/strict'
import { clave, guardable, repone, reponeYAvisa, toma } from '../src/js/conserva.js'

globalThis.document = { documentElement: { lang: 'es' } } // lo que se comprueba son los textos en español

const campo = (name, value, type = 'text') => ({ name, value, type, checked: false })
const form = (...elements) => ({ elements })

test('los secretos, los archivos y los botones no se guardan', () => {
  const f = form(campo('motivo', 'a'), campo('client_secret', 'x'), campo('token', 'x'), campo('pw', 'x', 'password'), campo('archivo', '', 'file'), campo('accion', 'guardar', 'submit'))
  assert.deepEqual(toma(f).map((c) => c[0]), ['motivo'])
  assert.equal(guardable(campo('', 'x')), false)
})

test('se repone el texto con la versión sobre la que se escribió, para que guardar no pise lo nuevo', () => {
  const antes = toma(form(campo('base', '7', 'hidden'), campo('hash', 'aa', 'hidden'), campo('envio', 'k1', 'hidden'), campo('contenido', 'lo mío', 'textarea')))
  const f = form(campo('base', '9', 'hidden'), campo('hash', 'bb', 'hidden'), campo('envio', 'k2', 'hidden'), campo('contenido', 'lo de otro', 'textarea'))
  assert.deepEqual(repone(f, antes), { antes: '7', ahora: '9' })
  assert.deepEqual(f.elements.map((c) => c.value), ['7', 'aa', 'k2', 'lo mío'])
})

test('si el texto ya es el mismo no se toca ni la versión', () => {
  const f = form(campo('base', '9', 'hidden'), campo('contenido', 'igual', 'textarea'))
  assert.equal(repone(f, [['base', '7', false], ['contenido', 'igual', false]]), null)
  assert.equal(f.elements[0].value, '9')
})

test('reponer y descartar avisan con «input» a los campos a la vista, para que la vista previa no quede con lo de antes', () => {
  const avisados = []
  const con = (name, value, type) => ({ ...campo(name, value, type), dispatchEvent: (e) => avisados.push(`${name}:${e.type}`) })
  const f = form(con('base', '7', 'hidden'), con('contenido', 'borrador', 'textarea'))
  reponeYAvisa(f, [['base', '7', false], ['contenido', 'original', false]])
  assert.deepEqual(avisados, ['contenido:input'])
})

test('cada copia es de una cuenta y un archivo', () => {
  assert.notEqual(clave('/a/b/editar', 'x.go', 'ana'), clave('/a/b/editar', 'x.go', 'eva'))
  assert.notEqual(clave('/a/b/editar', 'x.go', 'ana'), clave('/a/b/editar', 'y.go', 'ana'))
  assert.equal(clave('/a/b/editar', 'x.go', ''), null)
})

test('sin sesión la subida lo dice y conserva la selección', async () => {
  const { sinSesion } = await import('../src/islands/subir.js')
  assert.match(sinSesion(401, { error: 'Entra para participar.' }), /siguen elegidos/)
  assert.match(sinSesion(404, null), /siguen elegidos/)
  assert.equal(sinSesion(429, null), '')
})
