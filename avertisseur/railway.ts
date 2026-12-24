// Démarre l'avertisseur sur Railway (Function), à partir d'une version figée du dépôt : le fichier est comparé à son
// empreinte, puis gardé dans le dossier durable. Un changement dans le dépôt ne change donc rien ici.
const VERSION = "@VERSION@", EMPREINTE = "@AVERTISSEUR@";
const manque = ["RESEND_API_KEY", "CLE_INSCRIPTION"].filter((k) => !Bun.env[k]);
if (manque.length) {
  // Pas encore réglé : le service le dit au lieu de tomber en boucle. Ajouter les variables le redémarre.
  console.warn("En attente des variables : " + manque.join(", "));
  Bun.serve({ port: Number(Bun.env.PORT || 3000), fetch: () => Response.json({ erreur: "Pas encore réglé." }, { status: 503 }) });
} else {
  const sha = (b: Uint8Array) => new Bun.CryptoHasher("sha256").update(b).digest("hex");
  const chemin = `${Bun.env.DOSSIER || "/data"}/code-${VERSION.slice(0, 12)}/avertisseur.ts`, f = Bun.file(chemin);
  if (!(await f.exists()) || sha(await f.bytes()) !== EMPREINTE) {
    const r = await fetch(`https://raw.githubusercontent.com/${Bun.env.DEPOT}/${VERSION}/avertisseur/avertisseur.ts`);
    const b = new Uint8Array(await r.arrayBuffer());
    if (!r.ok || sha(b) !== EMPREINTE) throw new Error(`avertisseur.ts : ce n'est pas le fichier attendu (${r.status})`);
    await Bun.write(chemin, b);
  }
  // L'avertisseur ne démarre que comme programme principal : il tourne donc dans son propre processus.
  const p = Bun.spawn([process.execPath, chemin], { stdio: ["ignore", "inherit", "inherit"] });
  for (const s of ["SIGTERM", "SIGINT"] as const) process.on(s, () => p.kill(s));
  process.exit(await p.exited);
}
