// Mapa de un .geojson (internal/web/code_mapas.templ): acercar, desplazar, teclado y elegir un elemento. El dibujo ya viene
// hecho del servidor como SVG; aquí solo se cambia su viewBox y se marcan clases. No se inserta HTML.

export const ACERCA_MAX = 500
export const ALEJA_MAX = 4

// acercar escala la vista v = [x, y, ancho, alto] por f (menor que 1 acerca) sin mover el punto (px, py). base es la vista entera.
export const acercar = (v, base, f, px = v[0] + v[2] / 2, py = v[1] + v[3] / 2) => {
  const ancho = Math.min(Math.max(v[2] * f, base[2] / ACERCA_MAX), base[2] * ALEJA_MAX)
  const r = ancho / v[2]
  return [px - (px - v[0]) * r, py - (py - v[1]) * r, ancho, v[3] * r]
}

// encuadrar centra la vista en una caja {x, y, width, height} con margen, sin pasar del acercamiento máximo.
export const encuadrar = (base, caja) => {
  const f = Math.min(Math.max((caja.width * 1.4) / base[2], (caja.height * 1.4) / base[3], 0.05), ALEJA_MAX)
  const ancho = base[2] * f
  const alto = base[3] * f
  return [caja.x + caja.width / 2 - ancho / 2, caja.y + caja.height / 2 - alto / 2, ancho, alto]
}

const montados = new WeakMap()

export function montar(el) {
  const svg = el.querySelector('svg.mapa-dibujo')
  if (!svg) return
  const corte = new AbortController()
  montados.set(el, corte)
  const escucha = (nodo, tipo, fn, mas) => nodo.addEventListener(tipo, fn, { signal: corte.signal, ...mas })
  const base = svg.getAttribute('viewBox').split(' ').map(Number)
  let v = base
  const pon = (nueva) => {
    v = nueva
    svg.setAttribute('viewBox', v.join(' '))
  }
  // de píxeles de la ventana a unidades del dibujo
  const aDibujo = (x, y) => {
    const m = svg.getScreenCTM()
    return m ? new DOMPoint(x, y).matrixTransform(m.inverse()) : { x: v[0] + v[2] / 2, y: v[1] + v[3] / 2 }
  }
  const mueve = (dx, dy) => pon([v[0] + dx, v[1] + dy, v[2], v[3]])

  const formas = new Map([...svg.querySelectorAll('g[data-geo]')].map((g) => [g.dataset.geo, g]))
  const fichas = new Map([...el.querySelectorAll('details[data-geo]')].map((d) => [d.dataset.geo, d]))
  let elegido = null
  const marca = (i) => {
    formas.get(elegido)?.classList.remove('elegido')
    fichas.get(elegido)?.classList.remove('elegido')
    elegido = i
    formas.get(i)?.classList.add('elegido')
    fichas.get(i)?.classList.add('elegido')
  }
  const elige = (i) => {
    const f = fichas.get(i)
    if (!f) return
    f.open = true
    marca(i)
    f.scrollIntoView({ block: 'nearest' })
  }
  for (const [i, f] of fichas) {
    escucha(f, 'toggle', () => (f.open ? marca(i) : elegido === i && marca(null)))
  }

  for (const b of el.querySelectorAll('[hidden]')) b.hidden = false
  escucha(el, 'click', (e) => {
    const b = e.target.closest('button[data-mapa]')
    if (!b) return
    const accion = b.dataset.mapa
    if (accion === 'acercar') pon(acercar(v, base, 0.6))
    else if (accion === 'alejar') pon(acercar(v, base, 1 / 0.6))
    else if (accion === 'todo') pon(base)
    else if (accion === 'ver') {
      const i = b.closest('details[data-geo]').dataset.geo
      const g = formas.get(i)
      if (!g) return
      pon(encuadrar(base, g.getBBox()))
      marca(i)
      svg.scrollIntoView({ block: 'nearest' })
    }
  })

  // La rueda acerca solo con Ctrl o ⌘ (el gesto de pellizco) o con el mapa enfocado: si no, la página no se podría bajar.
  escucha(
    svg,
    'wheel',
    (e) => {
      if (!e.ctrlKey && !e.metaKey && document.activeElement !== svg) return
      e.preventDefault()
      const p = aDibujo(e.clientX, e.clientY)
      pon(acercar(v, base, Math.exp(Math.max(-60, Math.min(60, e.deltaY)) * 0.006), p.x, p.y))
    },
    { passive: false },
  )

  // arrastrar desplaza; dos dedos acercan; un toque sin moverse elige
  const dedos = new Map()
  let pulsado = null
  let arrastrado = false
  escucha(svg, 'pointerdown', (e) => {
    if (e.button !== 0) return
    if (!dedos.size) {
      pulsado = e.target.closest('g[data-geo]')?.dataset.geo ?? null
      arrastrado = false
    } else arrastrado = true
    dedos.set(e.pointerId, { x: e.clientX, y: e.clientY })
    svg.setPointerCapture(e.pointerId)
  })
  escucha(svg, 'pointermove', (e) => {
    const antes = dedos.get(e.pointerId)
    if (!antes) return
    const ahora = { x: e.clientX, y: e.clientY }
    if (dedos.size === 1) {
      if (!arrastrado && Math.hypot(ahora.x - antes.x, ahora.y - antes.y) < 4) return
      arrastrado = true
      const a = aDibujo(antes.x, antes.y)
      const b = aDibujo(ahora.x, ahora.y)
      mueve(a.x - b.x, a.y - b.y)
    } else if (dedos.size === 2) {
      const [, otro] = [...dedos].find(([id]) => id !== e.pointerId)
      const d0 = Math.hypot(antes.x - otro.x, antes.y - otro.y)
      const d1 = Math.hypot(ahora.x - otro.x, ahora.y - otro.y)
      if (d0 > 0 && d1 > 0) {
        const p = aDibujo((ahora.x + otro.x) / 2, (ahora.y + otro.y) / 2)
        pon(acercar(v, base, d0 / d1, p.x, p.y))
      }
    }
    dedos.set(e.pointerId, ahora)
  })
  escucha(svg, 'pointerup', (e) => {
    if (dedos.delete(e.pointerId) && !dedos.size && !arrastrado && pulsado !== null) elige(pulsado)
  })
  escucha(svg, 'pointercancel', (e) => dedos.delete(e.pointerId))

  escucha(el, 'keydown', (e) => {
    if (e.ctrlKey || e.metaKey || e.altKey) return
    if (e.key === 'Escape' && elegido !== null) {
      const f = fichas.get(elegido)
      marca(null)
      if (f) f.open = false
      e.stopPropagation()
      return
    }
    if (e.target !== svg) return
    const paso = 0.1
    const teclas = {
      ArrowLeft: () => mueve(-v[2] * paso, 0),
      ArrowRight: () => mueve(v[2] * paso, 0),
      ArrowUp: () => mueve(0, -v[3] * paso),
      ArrowDown: () => mueve(0, v[3] * paso),
      '+': () => pon(acercar(v, base, 0.6)),
      '=': () => pon(acercar(v, base, 0.6)),
      '-': () => pon(acercar(v, base, 1 / 0.6)),
      0: () => pon(base),
    }
    if (!teclas[e.key]) return
    e.preventDefault()
    e.stopPropagation()
    teclas[e.key]()
  })
}

export function desmontar(el) {
  montados.get(el)?.abort()
  montados.delete(el)
}
