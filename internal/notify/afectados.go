package notify

// KindAffected: una propuesta abierta en un proyecto quita o cambia algo que usa otro que la persona mantiene
// (internal/web/aviso_afectados.go). No es un evento (un webhook del proyecto de la propuesta nombraría proyectos ajenos): va
// directo a la bandeja, en los resúmenes. El aviso es del proyecto que usa y `detail.proyectos` lleva el de la propuesta: hay
// que poder leer los dos para verlo.
const KindAffected Kind = "afecta-fuera"
