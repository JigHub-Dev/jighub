package authz

// AccountSessions: ver y cerrar lo que puede actuar con una cuenta sin volver a entrar (sesiones del navegador, de `jh` y de
// `jig`, aplicaciones autorizadas y tokens), la propia y la de los agentes a cargo (internal/aparatos). Es de TokenMarked: el
// token de una persona lo lleva solo si ella lo marca. El de un agente no lo necesita para lo suyo: cerrar no da poder.
const AccountSessions Action = "account.sessions"
