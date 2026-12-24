// Un téléphone sans écran : ouvre le lien donné par le filtre et y fait les mêmes gestes que la page web.
// usage : node telephone.mjs essai <lien> <code> <site>   (tout le parcours, attaques comprises)
//         node telephone.mjs ouvrir|fermer <lien> <code> <site>
const enc = new TextEncoder(), dec = new TextDecoder(), hex = (u) => Buffer.from(u).toString("hex"), alea = (n) => crypto.getRandomValues(new Uint8Array(n));
export class Telephone {
  constructor(lien) { const u = new URL(lien); this.serveur = u.origin; [this.id, this.cle] = u.hash.slice(1).split("."); this.numero = 0; }
  async preparer() {
    const k = await crypto.subtle.importKey("raw", Buffer.from(this.cle, "base64url"), "HKDF", false, ["deriveBits"]);
    const d = async (u) => new Uint8Array(await crypto.subtle.deriveBits({ name: "HKDF", hash: "SHA-256", salt: new Uint8Array(), info: enc.encode("filtre-web 1 " + u) }, k, 256));
    const g = async (u) => crypto.subtle.importKey("raw", await d(u), "AES-GCM", false, ["encrypt", "decrypt"]);
    this.d = await g("demande"); this.r = await g("reponse"); this.telephone = hex(await d("telephone")); return this;
  }
  async boite(m, rid) { const iv = alea(12); return Buffer.concat([iv, new Uint8Array(await crypto.subtle.encrypt({ name: "AES-GCM", iv, additionalData: enc.encode(`demande|${this.id}|${rid}`) }, this.d, enc.encode(JSON.stringify(m))))]).toString("base64"); }
  async poster(corps) { const r = await fetch(this.serveur + "/v1/tel/demande", { method: "POST", headers: { "content-type": "application/json" }, body: JSON.stringify({ id: this.id, telephone: this.telephone, ...corps }) }); return [r.status, await r.json()]; }
  async dire(m, rid = hex(alea(16)), boite) {
    this.derniere = { rid, boite: boite ?? (await this.boite(m, rid)) };
    const [s, d] = await this.poster(this.derniere); if (s !== 200) return { statut: s, corps: d };
    const b = Buffer.from(d.boite, "base64");
    return JSON.parse(dec.decode(await crypto.subtle.decrypt({ name: "AES-GCM", iv: b.subarray(0, 12), additionalData: enc.encode(`reponse|${this.id}|${rid}`) }, this.r, b.subarray(12))));
  }
  async entrer(code) { const b = await this.dire({ t: "bonjour" }); if (b.statut !== 200) return b; const e = await this.dire({ t: "entrer", defi: b.corps.defi, code, appareil: "Essai" }); this.visite = e.corps.visite; this.numero = 0; return e; }
  faire(geste, corps = {}) { return this.dire({ t: "faire", visite: this.visite, numero: ++this.numero, geste, corps }); }
}
let rates = 0;
const point = (ok, quoi, d) => { if (!ok) rates++; console.log(`${ok ? "OK  " : "RATE"} ${quoi}${ok ? "" : "  " + JSON.stringify(d)?.slice(0, 300)}`); };
async function essai(lien, code, site) {
  const t = await new Telephone(lien).preparer(); let r;
  r = await t.entrer("pas-le-code"); point(r.statut === 401 || r.statut === 403, "distance : mauvais code refusé", r);
  r = await t.entrer(code); point(r.statut === 200, "distance : bon code accepté", r);
  const entree = t.derniere;
  r = await t.dire(null, entree.rid, entree.boite); point(r.statut === 409, "distance : entrée enregistrée puis rejouée, refusée", r);
  r = await t.faire("ouvrir", { adresse: "https://" + site + "/page", duree: "1h" }); point(r.statut === 200 && r.corps.fin, "distance : site ouvert pour 1 heure", r);
  const geste = t.derniere;
  r = await t.dire(null, geste.rid, geste.boite); point(r.statut === 409, "distance : ordre rejoué, refusé", r);
  r = await t.dire(null, hex(alea(16)), geste.boite).catch((e) => ({ statut: 0 })); point(r.statut !== 200, "distance : ordre détourné vers une autre demande, sans effet", r);
  for (const g of ["desinstallation", "pause", "code"]) { r = await t.faire(g, { code }); point(r.statut === 400, `distance : « ${g} » impossible à distance`, r); }
  r = await t.faire("voir"); point(r.statut === 200 && r.corps.sites.some((s) => s.nom.includes(site)), "distance : la liste montre le site ouvert", r);
  const faux = await new Telephone(lien.slice(0, -4) + "AAAA").preparer(); r = await faux.dire({ t: "bonjour" }); point(r.statut === 410, "distance : lien abîmé refusé par le serveur", r);
  faux.telephone = t.telephone; r = await Promise.race([faux.dire({ t: "bonjour" }).catch(() => ({ statut: 0 })), new Promise((ok) => setTimeout(ok, 3000, { statut: 0 }))]); point(r.statut !== 200, "distance : boîte faite avec une autre clé, sans réponse", r);
  await t.faire("quitter"); r = await t.faire("voir"); point(r.statut === 401, "distance : visite finie après la sortie", r);
}
const [, moi, quoi, lien, code, site] = process.argv;
if (moi && import.meta.url.endsWith("/telephone.mjs") && quoi) {
  if (quoi === "essai") await essai(lien, code, site);
  else {
    const t = await new Telephone(lien).preparer(), e = await t.entrer(code); point(e.statut === 200, "distance : entrée", e);
    let r; if (quoi === "ouvrir") r = await t.faire("ouvrir", { adresse: site, duree: "toujours" });
    else { const v = await t.faire("voir"); r = await t.faire("fermer", { id: v.corps.sites?.find((s) => s.nom.includes(site))?.id }); }
    point(r.statut === 200, `distance : ${quoi} ${site}`, r); await t.faire("quitter");
  }
  process.exit(rates ? 1 : 0);
}
