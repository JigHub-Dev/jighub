// Recorte cuadrado de la foto de perfil: se arrastra la imagen (o se usan las flechas) y se acerca. Solo anota en el formulario
// qué cuadro de la imagen se quiere; el recorte y la recodificación los hace el servidor.
import { tx } from './idioma.js'
const VISTA = 560
const MAX_BYTES = 5 * 1024 * 1024
const estados = new WeakMap()

const crea = (tag, atributos = {}) => {
  const el = document.createElement(tag)
  for (const [k, v] of Object.entries(atributos)) el.setAttribute(k, v)
  return el
}

export function montar(el) {
  const form = el.closest('form')
  const archivo = form && form.querySelector('input[type=file]')
  if (!archivo) return
  // El nombre del archivo elegido, junto al botón en español que sustituye al del navegador.
  const elegidoNombre = form.querySelector('[data-foto-nombre]')
  const nombra = () => {
    if (elegidoNombre) elegidoNombre.textContent = archivo.files && archivo.files[0] ? archivo.files[0].name : tx('No image chosen', 'Ninguna imagen elegida')
  }
  nombra()
  archivo.addEventListener('change', nombra)
  estados.set(el, () => archivo.removeEventListener('change', nombra))
  if (!window.createImageBitmap) return

  const lienzo = crea('canvas', {
    class: 'recorte-lienzo',
    width: VISTA,
    height: VISTA,
    tabindex: '0',
    role: 'application',
    'aria-label': tx('Photo crop. Arrows move the image; plus and minus zoom in and out.', 'Recorte de la foto. Flechas para mover la imagen; más y menos para acercar o alejar.'),
  })
  const zoom = crea('input', { type: 'range', id: 'recorte-zoom', min: '1', max: '4', step: '0.01', value: '1' })
  const rotulo = crea('label', { for: 'recorte-zoom' })
  rotulo.textContent = tx('Zoom', 'Acercar')
  const fila = crea('div', { class: 'recorte-zoom' })
  fila.append(rotulo, zoom)
  const aviso = crea('p', { class: 'campo-error', role: 'alert' })
  const panel = crea('div', { class: 'recorte-panel' })
  panel.append(lienzo, fila)
  panel.hidden = aviso.hidden = true
  el.replaceChildren(panel, aviso)

  let imagen = null
  let z = 1
  let cx = 0
  let cy = 0
  let turno = 0

  const lado = () => Math.min(imagen.width, imagen.height) / z
  const anota = (x, y, l) => {
    form.elements.x.value = x
    form.elements.y.value = y
    form.elements.lado.value = l
  }
  const pinta = () => {
    if (!imagen) return
    const s = lado()
    cx = Math.min(Math.max(cx, s / 2), imagen.width - s / 2)
    cy = Math.min(Math.max(cy, s / 2), imagen.height - s / 2)
    const ctx = lienzo.getContext('2d')
    ctx.clearRect(0, 0, VISTA, VISTA)
    ctx.imageSmoothingQuality = 'high'
    ctx.drawImage(imagen, cx - s / 2, cy - s / 2, s, s, 0, 0, VISTA, VISTA)
    anota(Math.round(cx - s / 2), Math.round(cy - s / 2), Math.round(s))
  }
  const acerca = (v) => {
    z = Math.min(Math.max(v, 1), 4)
    zoom.value = z
    pinta()
  }
  const suelta = () => {
    if (imagen) imagen.close()
    imagen = null
    anota('', '', '')
    panel.hidden = aviso.hidden = true
  }
  const falla = (texto) => {
    aviso.textContent = texto
    aviso.hidden = false
  }

  const elegido = async () => {
    const t = ++turno
    suelta()
    const f = archivo.files && archivo.files[0]
    if (!f) return
    if (f.size > MAX_BYTES) return falla(tx('The image is over 5 MB. Choose a smaller one.', 'La imagen pesa más de 5 MB. Elige una más pequeña.'))
    let nueva
    try {
      nueva = await createImageBitmap(f, { imageOrientation: 'from-image' })
    } catch {
      if (t === turno) falla(tx('We couldn’t open that image. Use JPG, PNG, WebP or GIF.', 'No pudimos abrir esa imagen. Usa JPG, PNG, WebP o GIF.'))
      return
    }
    if (t !== turno) return nueva.close()
    imagen = nueva
    cx = imagen.width / 2
    cy = imagen.height / 2
    panel.hidden = false
    acerca(1)
  }

  let previo = null
  const baja = (e) => {
    if (e.button !== 0) return
    previo = [e.clientX, e.clientY]
    lienzo.setPointerCapture(e.pointerId)
  }
  const mueve = (e) => {
    if (!previo || !imagen) return
    const k = lado() / lienzo.getBoundingClientRect().width
    cx -= (e.clientX - previo[0]) * k
    cy -= (e.clientY - previo[1]) * k
    previo = [e.clientX, e.clientY]
    pinta()
  }
  const sube = () => (previo = null)
  const tecla = (e) => {
    if (!imagen) return
    const paso = lado() / 20
    const flechas = { ArrowLeft: [-1, 0], ArrowRight: [1, 0], ArrowUp: [0, -1], ArrowDown: [0, 1] }
    if (flechas[e.key]) {
      cx += flechas[e.key][0] * paso
      cy += flechas[e.key][1] * paso
      pinta()
    } else if (e.key === '+' || e.key === '=') acerca(z + 0.1)
    else if (e.key === '-') acerca(z - 0.1)
    else return
    e.preventDefault()
  }

  archivo.addEventListener('change', elegido)
  zoom.addEventListener('input', () => acerca(Number(zoom.value)))
  lienzo.addEventListener('pointerdown', baja)
  lienzo.addEventListener('pointermove', mueve)
  lienzo.addEventListener('pointerup', sube)
  lienzo.addEventListener('pointercancel', sube)
  lienzo.addEventListener('keydown', tecla)
  estados.set(el, () => {
    turno++
    suelta()
    archivo.removeEventListener('change', nombra)
    archivo.removeEventListener('change', elegido)
  })
  if (archivo.files && archivo.files.length) elegido()
}

export function desmontar(el) {
  const fin = estados.get(el)
  if (fin) fin()
  estados.delete(el)
  el.replaceChildren()
}
