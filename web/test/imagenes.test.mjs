import test from 'node:test'
import assert from 'node:assert/strict'
import { entradas, nombreDeImagen, usadas } from '../src/islands/imagenes.js'

const hora = new Date(2026, 11, 22, 23, 5, 9)

test('el nombre lleva la hora y no repite', () => {
  assert.equal(nombreDeImagen('image.png', 'image/png', hora), 'pegada-20261222-230509.png')
  assert.equal(nombreDeImagen('Diagrama Año (2).JPEG', 'image/jpeg', hora), 'diagrama-ano-2-20261222-230509.jpg')
  assert.equal(nombreDeImagen('a/b c', 'image/gif', hora), 'a-b-c-20261222-230509.gif')
  assert.equal(nombreDeImagen('', 'image/png', hora, ['pegada-20261222-230509.png']), 'pegada-20261222-230509-2.png')
})

test('solo entran las imágenes que el texto sigue enlazando, junto al .md', async () => {
  const imagenes = [
    { nombre: 'a.png', archivo: new Blob(['A']) },
    { nombre: 'b.png', archivo: new Blob(['B']) },
  ]
  const texto = '# T\n![](imagenes/a.png)\n'
  assert.deepEqual(usadas(texto, imagenes), [imagenes[0]])
  const campos = { ruta: 'docs/guia.md', rutaOrig: 'docs/guia.md', base: '7', eol: 'crlf', motivo: 'm', notas: '' }
  const e = entradas(campos, texto, imagenes)
  assert.deepEqual(
    e.map(([n, v]) => [n, typeof v === 'string' ? v : 'blob']),
    [['carpeta', ''], ['motivo', 'm'], ['notas', ''], ['base', '7'], ['reemplaza', 'docs/guia.md'], ['ruta', 'docs/guia.md'], ['archivo', 'blob'], ['ruta', 'docs/imagenes/a.png'], ['archivo', 'blob']],
  )
  assert.equal(await e[6][1].text(), '# T\r\n![](imagenes/a.png)\r\n')
  assert.equal(e[6][2], 'guia.md')
  // Un archivo nuevo no confirma reemplazar nada: si ya existe, el servidor lo dice.
  const nuevo = entradas({ ...campos, ruta: 'x.md', rutaOrig: '', eol: 'lf' }, texto, imagenes)
  assert.ok(!nuevo.some(([n]) => n === 'reemplaza'))
  assert.equal(nuevo.at(-2)[1], 'imagenes/a.png')
})
