// Transfert chiffré de gros fichiers vers et depuis la machine d'essai (le dépôt est public).
import crypto from "node:crypto";
import fs from "node:fs";
const [mode, a, b, c] = process.argv.slice(2);
const oaep = (key) => ({ key: fs.readFileSync(key), oaepHash: "sha256" });
// Format : clé RSA chiffrée (384 octets) | iv (12) | contrôle (16) | contenu
const ouvrir = (tout, privee) => {
  const s = crypto.privateDecrypt(oaep(privee), tout.subarray(0, 384));
  const d = crypto.createDecipheriv("aes-256-gcm", s, tout.subarray(384, 396)); d.setAuthTag(tout.subarray(396, 412));
  return Buffer.concat([d.update(tout.subarray(412)), d.final()]);
};
if (mode === "sceller") { // fichier, clé publique, sortie
  const s = crypto.randomBytes(32), iv = crypto.randomBytes(12), e = crypto.createCipheriv("aes-256-gcm", s, iv);
  const d = Buffer.concat([e.update(fs.readFileSync(a)), e.final()]);
  fs.writeFileSync(c, Buffer.concat([crypto.publicEncrypt(oaep(b), s), iv, e.getAuthTag(), d]));
} else if (mode === "ouvrir") { // fichier, clé privée, sortie
  fs.writeFileSync(c, ouvrir(fs.readFileSync(a), b));
} else if (mode === "attendre") { // chemin dans le dépôt, branche, sortie
  const u = `https://api.github.com/repos/${process.env.GITHUB_REPOSITORY}/contents/${a}?ref=${b}`;
  for (let i = 0; i < 90; i++) {
    const r = await fetch(u, { headers: { authorization: `Bearer ${process.env.GITHUB_TOKEN}`, accept: "application/vnd.github.raw+json" } });
    if (r.ok) { fs.writeFileSync(c, Buffer.from(await r.arrayBuffer())); console.log("reçu"); process.exit(0); }
    if (r.status !== 404) console.log(`réponse ${r.status}`);
    await new Promise((f) => setTimeout(f, 10000));
  }
  console.error("rien reçu"); process.exit(1);
}
