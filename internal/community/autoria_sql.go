package community

// AuthoredSQL es la condición «este @N (alias t de trunk_index) es de alguna de estas cuentas», para otras consultas que
// recorren varios proyectos (internal/bitacora). Usa $1 (nombres en minúsculas) y $2 (identificadores de proyecto).
const AuthoredSQL = mineSet
