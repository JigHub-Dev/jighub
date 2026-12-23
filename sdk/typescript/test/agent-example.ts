// Ejemplo: un agente toma el siguiente issue de la cola y propone el cambio.
//
// `solve` es tu agente: recibe el encargo y una función para leer archivos de texto, y devuelve `{ruta: contenido nuevo}`
// (vacío si no supo resolverlo):
//
//   const client = new Client(url, { token: process.env.JIGHUB_TOKEN }); // el token del agente
//   await proposeNextIssue(client, "acme", "web", solve);

import type { Client, Prop } from "../src/index.ts";

export type Solve = (brief: string, read: (path: string) => Promise<string>) => Promise<Record<string, string>>;

/**
 * Devuelve la propuesta, o `undefined` si no había nada que tomar o `solve` no propuso cambios. El issue sigue tomado 2
 * horas: si la propuesta tarda en entrar, renuévalo (`client.issues.renewQueued`) o volverá a repartirse.
 */
export async function proposeNextIssue(client: Client, org: string, project: string, solve: Solve): Promise<Prop | undefined> {
  const taken = await client.issues.takeNext(org, project, {});
  if (!taken.taken) return undefined;
  const number = String(taken.number);
  const release = (reason: string) =>
    client.issues.releaseQueued(org, project, number, { tried: "Leer el encargo y proponer un cambio.", reason });

  let proposal: Prop;
  try {
    // Todo se lee del mismo @N, que es también la base de la propuesta.
    const { tip } = await client.projects.trunk(org, project);
    const read = async (path: string) => (await client.code.file(org, project, { path, ref: String(tip) })).content;
    const changed = Object.entries(await solve(taken.brief ?? "", read));
    if (changed.length === 0) {
      await release("El agente no supo resolverlo.");
      return undefined;
    }
    proposal = await client.proposals.create(org, project, {
      title: taken.title ?? `Issue #${number}`,
      body: `fixes #${number}`, // al unirla, quien revisa puede cerrar el issue
      base_tx: tip,
      files: changed.map(([path, content]) => ({ path, content })),
      patch: "",
      note: "",
      draft: false,
    });
  } catch (error) {
    // Solo el tipo: el texto de un error puede llevar datos que no deben quedar en el issue.
    await release(`Falló al resolverlo o proponerlo (${error instanceof Error ? error.name : "error"}).`);
    throw error;
  }
  await client.issues.createComment(org, project, number, { body: `Propuse el cambio: ${proposal.url}` });
  return proposal;
}
