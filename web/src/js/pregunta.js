// El «¿Seguro?» de jighub, en un <dialog> de la página. No se usa window.confirm: los navegadores integrados en otras
// aplicaciones y las pestañas con los avisos silenciados no lo enseñan y contestan «no», y el botón parece no hacer nada.

import { tx } from './idioma.js'

export function pregunta(texto, { aceptar = tx('Continue', 'Continuar'), peligro = false, detalle = null } = {}) {
  return new Promise((resuelve) => {
    const d = document.createElement('dialog')
    d.className = 'dialogo dialogo-pregunta'
    d.setAttribute('role', 'alertdialog')
    d.setAttribute('aria-labelledby', 'pregunta-t')
    const p = document.createElement('p')
    p.id = 'pregunta-t'
    p.textContent = texto
    const acciones = document.createElement('div')
    acciones.className = 'form-acciones'
    const pon = (rotulo, clase, valor) => {
      const b = document.createElement('button')
      b.type = 'button'
      b.className = `btn ${clase}`.trim()
      b.textContent = rotulo
      b.addEventListener('click', () => d.close(valor))
      acciones.append(b)
      return b
    }
    const cancelar = pon(tx('Cancel', 'Cancelar'), '', '')
    pon(aceptar, peligro ? 'btn-peligro' : 'btn-primario', 'si')
    // `detalle` es el id de un <template> de la página con lo que hay que saber antes de contestar (enlaces para revisarlo).
    const mas = detalle && document.getElementById(detalle)
    d.append(p)
    if (mas) d.append(mas.content.cloneNode(true))
    d.append(acciones)
    d.addEventListener('close', () => {
      d.remove()
      resuelve(d.returnValue === 'si')
    }, { once: true })
    document.body.append(d)
    d.showModal()
    cancelar.focus()
  })
}

// opcionesDelBoton toma del botón el rótulo y si es peligroso. `data-aceptar` es para un botón cuyo texto dice el estado
// («Destacado 1») y no lo que se va a hacer.
export function opcionesDelBoton(boton) {
  const rotulo = boton?.getAttribute?.('data-aceptar') || boton?.textContent?.trim().replace(/\s+/g, ' ')
  return {
    aceptar: rotulo && rotulo.length <= 40 ? rotulo : tx('Continue', 'Continuar'),
    peligro: Boolean(boton?.classList?.contains('btn-peligro')),
    detalle: boton?.getAttribute?.('data-detalle') || null,
  }
}

export function preguntaPorBoton(texto, boton) {
  return pregunta(texto, opcionesDelBoton(boton))
}
