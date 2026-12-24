// Fichiers d'essai transmis chiffrés à la machine : clé créée par elle, jamais enregistrée ailleurs.
import crypto from "node:crypto";
import fs from "node:fs";
const [mode, nom, cle, ...fichiers] = process.argv.slice(2);
if (mode === "cle") {
  const k = crypto.generateKeyPairSync("rsa", { modulusLength: 3072, publicKeyEncoding: { type: "spki", format: "pem" }, privateKeyEncoding: { type: "pkcs8", format: "pem" } });
  fs.writeFileSync("publique.pem", k.publicKey); fs.writeFileSync("privee.pem", k.privateKey, { mode: 0o600 });
} else if (mode === "envoyer") {
  const s = crypto.randomBytes(32), iv = crypto.randomBytes(12), c = crypto.createCipheriv("aes-256-gcm", s, iv);
  const d = Buffer.concat([c.update(JSON.stringify(Object.fromEntries(fichiers.map((f) => [f.split("/").pop(), fs.readFileSync(f, "utf8")])))), c.final()]);
  fs.writeFileSync(nom, JSON.stringify({ k: crypto.publicEncrypt({ key: fs.readFileSync(cle), oaepHash: "sha256" }, s).toString("base64"), iv: iv.toString("base64"), t: c.getAuthTag().toString("base64"), d: d.toString("base64") }));
} else if (mode === "recevoir") {
  const u = `https://api.github.com/repos/${process.env.GITHUB_REPOSITORY}/contents/${nom}.json?ref=envois`;
  for (let i = 0; i < 60; i++) {
    const r = await fetch(u, { headers: { authorization: `Bearer ${process.env.GITHUB_TOKEN}`, accept: "application/vnd.github.raw+json" } }).catch((e) => console.log("réseau :", e.cause?.code ?? e.message));
    if (r?.ok) {
      const e = await r.json(), b = (x) => Buffer.from(x, "base64");
      const s = crypto.privateDecrypt({ key: fs.readFileSync("privee.pem"), oaepHash: "sha256" }, b(e.k));
      const c = crypto.createDecipheriv("aes-256-gcm", s, b(e.iv)); c.setAuthTag(b(e.t));
      for (const [f, t] of Object.entries(JSON.parse(Buffer.concat([c.update(b(e.d)), c.final()]).toString()))) fs.writeFileSync(f, t);
      fs.rmSync("privee.pem"); console.log("reçu"); process.exit(0);
    }
    await new Promise((f) => setTimeout(f, 10000));
  }
  console.error("rien reçu"); process.exit(1);
}
