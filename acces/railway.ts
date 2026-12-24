// Démarre l'accès sur Railway (Function), à partir d'une version figée du dépôt : chaque fichier est comparé à son
// empreinte, puis gardé dans le dossier durable. Un changement dans le dépôt ne change donc rien ici.
const VERSION = "@VERSION@";
const FICHIERS: Record<string, string> = { "acces.ts": "@ACCES@", "page.html": "@PAGE@" };
const dossier = `${Bun.env.DOSSIER || "/data"}/code-${VERSION.slice(0, 12)}`, sha = (b: Uint8Array) => new Bun.CryptoHasher("sha256").update(b).digest("hex");
for (const [nom, attendu] of Object.entries(FICHIERS)) {
  const f = Bun.file(`${dossier}/${nom}`);
  if ((await f.exists()) && sha(await f.bytes()) === attendu) continue;
  const r = await fetch(`https://raw.githubusercontent.com/${Bun.env.DEPOT}/${VERSION}/acces/${nom}`);
  const b = new Uint8Array(await r.arrayBuffer());
  if (!r.ok || sha(b) !== attendu) throw new Error(`${nom} : ce n'est pas le fichier attendu (${r.status})`);
  await Bun.write(`${dossier}/${nom}`, b);
}
(await import(`${dossier}/acces.ts`)).lancer(Bun.env);
