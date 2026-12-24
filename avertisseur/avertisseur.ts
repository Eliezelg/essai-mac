// Avertisseur du filtre web : reçoit les signaux d'un PC et prévient par mail la personne qui a accepté de l'être.
// Un seul fichier, sans dépendance, pour Bun (Railway Function) ou Node 22+.
//
// Variables :
//   RESEND_API_KEY   clé Resend, limitée à l'envoi depuis le domaine de EXPEDITEUR
//   EXPEDITEUR       ex. « Filtre web <filtre@exemple.com> »
//   CLE_INSCRIPTION  mot de passe d'inscription (32 caractères au hasard) : sans lui, personne ne peut inscrire de PC
//   ADRESSE          adresse publique de ce service, sans / final (sinon RAILWAY_PUBLIC_DOMAIN)
//   DOSSIER          dossier durable des données (défaut /data)
//   FUSEAU           fuseau des dates dans les mails (défaut Europe/Paris)
//   PORT             port d'écoute
//
// Ce que le service sait d'un PC : le nom choisi, l'adresse prévenue, le dernier contact et les derniers signaux.
// Jamais les sites visités ni bloqués : le PC ne les envoie pas.
import { createHash, randomBytes, timingSafeEqual } from "node:crypto";
import { existsSync, mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { createServer } from "node:http";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

const JOUR = 24 * 3600e3;
// Silence toléré avant de prévenir : selon que le dernier signe annonçait ou non un ordinateur éteint.
const SILENCE = 4 * JOUR, SILENCE_ETEINT = 15 * JOUR;
const MAILS_PAR_JOUR = 8, DEMANDES_PAR_JOUR = 20, DEMANDES_PAR_ADRESSE = 4;

type Pc = { id: string; jeton: string; arret: string; pc: string; destinataire: string; depuis: number; contact: number; eteint: boolean; silence: boolean; vus: string[]; envois: number[] };
type Demande = { empreinte: string; pc: string; destinataire: string; fin: number; essais: number };
type Donnees = { pcs: Pc[]; demandes: Demande[]; compte: { quand: number; a: string }[] };
export type Courrier = { a: string; objet: string; texte: string; cle: string };
type Options = { dossier?: string; envoyer: (c: Courrier) => Promise<void>; cle: string; adresse: string; maintenant?: () => number; fuseau?: string };

// Ce que la personne lit. Le PC n'envoie qu'un de ces mots, jamais de texte libre.
const SIGNAUX: Record<string, string> = {
  arret: "Le service du filtre a été arrêté à la main. Le filtre a essayé de redémarrer tout seul.",
  coupure: "Le programme du filtre a été coupé de force pendant que l'ordinateur marchait. Il a redémarré.",
  service: "Le service du filtre a été supprimé ou désactivé dans Windows. Le filtre l'a remis en place.",
  veille: "La surveillance qui relance le filtre a été supprimée ou désactivée. Le filtre l'a remise en place.",
  navigateurs: "Les réglages qui relient les navigateurs au filtre ont été modifiés. Le filtre les a remis en place.",
  parefeu: "Une règle de pare-feu du filtre a été retirée. Le filtre l'a remise en place.",
  reglages: "Les fichiers du filtre ont été modifiés ou effacés en dehors du programme. Le filtre a repris sa dernière bonne copie, ou fermé les navigateurs s'il n'en avait plus.",
  secours: "Le fichier de secours a été lancé : il retire le filtre sans demander le code. Le filtre n'est sans doute plus en place.",
  desinstalle: "Le filtre a été désinstallé avec le code administrateur. Il n'est plus en place.",
  miseajour: "L'installateur du filtre a été relancé sur l'ordinateur, par exemple pour une mise à jour.",
  codechange: "Le code administrateur du filtre a été changé.",
  codeoublie: "Un nouveau code administrateur a été choisi avec le code de secours.",
  essai: "Ceci est un essai demandé depuis le filtre. Tout va bien.",
};
const SIGNES = new Set(["presence", "extinction"]);

const sha = (s: string) => createHash("sha256").update(s).digest("hex");
const tirer = (n: number) => randomBytes(n).toString("hex");
const pareil = (a: string, b: string) => { const x = Buffer.from(sha(a)), y = Buffer.from(sha(b)); return timingSafeEqual(x, y); };
const echapper = (s: string) => s.replace(/[&<>"']/g, (c) => `&#${c.charCodeAt(0)};`);
const uneLigne = (s: unknown, max: number) => (typeof s === "string" ? s.replace(/[\p{C}\u2028\u2029]/gu, " ").trim().slice(0, max) : "");
const CLAIR = "ABCDEFGHJKMNPQRSTUVWXYZ23456789";
const tirerCode = () => [...randomBytes(10)].map((b) => CLAIR[b % CLAIR.length]).join("");
const forme = (c: string) => c.toUpperCase().replace(/[^A-Z0-9]/g, "");

class Refus extends Error { code: number; constructor(code: number, message: string) { super(message); this.code = code; } }

export function creer(o: Options) {
  const maintenant = o.maintenant ?? Date.now;
  const fichier = o.dossier ? join(o.dossier, "avertisseur.json") : "";
  let d: Donnees = { pcs: [], demandes: [], compte: [] };
  if (fichier) { mkdirSync(o.dossier!, { recursive: true }); if (existsSync(fichier)) d = JSON.parse(readFileSync(fichier, "utf8")); }
  const garder = () => { if (fichier) { writeFileSync(fichier + ".tmp", JSON.stringify(d), { mode: 0o600 }); renameSync(fichier + ".tmp", fichier); } };
  const date = (t: number) => new Date(t).toLocaleString("fr-FR", { timeZone: o.fuseau || "Europe/Paris", dateStyle: "full", timeStyle: "short" }) + ` (${o.fuseau || "Europe/Paris"})`;

  const pied = (p: Pc) => `\n\n--\nTu reçois ce mail parce que tu as accepté d'être prévenu(e) pour « ${p.pc} ».\nPour ne plus rien recevoir : ${o.adresse}/arret#${p.id}.${p.arret}`;
  async function ecrire(p: Pc, objet: string, texte: string, cle: string) {
    await o.envoyer({ a: p.destinataire, objet, texte: texte + pied(p), cle });
  }

  async function demander(c: any) {
    if (!o.cle || typeof c.cle !== "string" || !pareil(c.cle, o.cle)) throw new Refus(403, "Cette adresse de l'avertisseur n'est pas la bonne.");
    const a = uneLigne(c.destinataire, 200).toLowerCase(), pc = uneLigne(c.pc, 60);
    if (!/^[^\s@<>,;"']+@[^\s@<>,;"']+\.[^\s@<>,;"'.]{2,}$/.test(a)) throw new Refus(400, "Cette adresse mail n'est pas valide.");
    if (!pc) throw new Refus(400, "Donne un nom à cet ordinateur.");
    const n = maintenant();
    d.compte = d.compte.filter((x) => n - x.quand < JOUR);
    if (d.compte.length >= DEMANDES_PAR_JOUR || d.compte.filter((x) => x.a === sha(a)).length >= DEMANDES_PAR_ADRESSE) throw new Refus(429, "Trop de demandes aujourd'hui. Réessaie demain.");
    const code = tirerCode();
    d.compte.push({ quand: n, a: sha(a) });
    d.demandes = d.demandes.filter((x) => x.fin > n && !(x.destinataire === a && x.pc === pc)).slice(-200);
    d.demandes.push({ empreinte: sha(code), pc, destinataire: a, fin: n + 2 * JOUR, essais: 0 });
    garder();
    await o.envoyer({
      a, cle: "demande-" + sha(code).slice(0, 24), objet: `Veux-tu être prévenu(e) pour « ${pc} » ?`,
      texte: `Bonjour,\n\nQuelqu'un a installé un filtre web sur l'ordinateur « ${pc} » et a donné ton adresse pour que tu sois prévenu(e) par mail si ce filtre est arrêté, modifié ou retiré.\n\nSi tu es d'accord, donne-lui ce code, valable deux jours :\n\n    ${code.slice(0, 5)}-${code.slice(5)}\n\nTu ne verras jamais les sites visités : tu recevras seulement un mail quand on touche au filtre, ou quand l'ordinateur ne donne plus de nouvelles depuis plusieurs jours.\n\nSi tu n'es pas d'accord, ou si cela ne te dit rien, ne fais rien : tu ne recevras rien d'autre.`,
    });
    return { ok: true };
  }

  async function confirmer(c: any) {
    const n = maintenant(), a = uneLigne(c.destinataire, 200).toLowerCase(), e = sha(forme(String(c.code ?? "").slice(0, 40)));
    const x = d.demandes.find((x) => x.destinataire === a && x.pc === uneLigne(c.pc, 60) && x.fin > n);
    if (!x || x.essais >= 10) throw new Refus(403, "Ce code n'est plus valable. Refais une demande.");
    if (x.empreinte !== e) { x.essais++; garder(); throw new Refus(403, "Ce n'est pas le code reçu par cette personne."); }
    const secret = tirer(32), arret = tirer(16);
    const p: Pc = { id: tirer(8), jeton: sha(secret), arret, pc: x.pc, destinataire: a, depuis: n, contact: n, eteint: false, silence: false, vus: [], envois: [] };
    d.demandes = d.demandes.filter((y) => y !== x);
    d.pcs.push(p);
    garder();
    await ecrire(p, `Tu seras prévenu(e) pour « ${p.pc} »`, `Bonjour,\n\nC'est en place : tu recevras un mail si le filtre web de « ${p.pc} » est arrêté, modifié ou retiré, ou si cet ordinateur ne donne plus de nouvelles pendant plusieurs jours.`, `accueil-${p.id}`).catch(() => {});
    return { jeton: `${p.id}.${secret}` };
  }

  function trouver(j: unknown): Pc {
    const [id, secret] = String(j ?? "").split(".");
    const p = d.pcs.find((p) => p.id === id);
    if (!p || !secret || !pareil(p.jeton, sha(secret))) throw new Refus(410, "Cet ordinateur n'est plus inscrit.");
    return p;
  }

  async function signaler(c: any) {
    const p = trouver(c.jeton), n = maintenant(), genre = String(c.genre), id = uneLigne(c.id, 64);
    if (!SIGNES.has(genre) && !SIGNAUX[genre]) throw new Refus(400, "Signal inconnu.");
    // Un signal gardé en attente faute de réseau peut arriver tard : la date dite par le PC est reprise si elle se tient.
    const quand = typeof c.quand === "number" && c.quand <= n + 3600e3 && c.quand > n - 60 * JOUR ? c.quand : n;
    p.contact = n; p.silence = false;
    if (SIGNES.has(genre)) { p.eteint = genre === "extinction"; garder(); return { ok: true }; }
    p.eteint = false;
    if (id && p.vus.includes(id)) { garder(); return { ok: true }; }
    p.envois = p.envois.filter((t) => n - t < JOUR);
    const dernier = genre === "secours" || genre === "desinstalle";
    if (p.envois.length >= MAILS_PAR_JOUR && !dernier) { garder(); return { ok: true, limite: true }; }
    const suite = p.envois.length === MAILS_PAR_JOUR - 1 && !dernier ? "\n\nIl y a eu beaucoup de signaux aujourd'hui : les suivants ne te seront pas envoyés avant demain, sauf si le filtre est retiré." : "";
    await ecrire(p, genre === "essai" ? `Essai : filtre web de « ${p.pc} »` : `Filtre web de « ${p.pc} » : on y a touché`, `Bonjour,\n\n${SIGNAUX[genre]}\n\nOrdinateur : ${p.pc}\nQuand : ${date(quand)}${genre === "essai" ? "" : "\n\nCe n'est pas forcément grave : une panne ou une mise à jour peut aussi causer ce signal. Le mieux est d'en parler."}${suite}`, `signal-${p.id}-${id || tirer(8)}`);
    p.envois.push(n);
    if (id) p.vus = [...p.vus, id].slice(-50);
    if (dernier) d.pcs = d.pcs.filter((x) => x !== p);
    garder();
    return { ok: true };
  }

  async function arreter(c: any) {
    const p = trouver(c.jeton);
    await ecrire(p, `Filtre web de « ${p.pc} » : tu ne seras plus prévenu(e)`, `Bonjour,\n\nLa personne qui gère le filtre de « ${p.pc} » a choisi, avec le code administrateur, de ne plus te prévenir. Tu ne recevras plus rien.`, `fin-${p.id}`);
    d.pcs = d.pcs.filter((x) => x !== p); garder();
    return { ok: true };
  }

  function refuser(c: any) {
    const [id, a] = String(c.lien ?? "").split(".");
    const p = d.pcs.find((p) => p.id === id);
    if (p && a && pareil(p.arret, a)) { d.pcs = d.pcs.filter((x) => x !== p); garder(); }
    return { ok: true };
  }

  // À appeler régulièrement : prévient quand un ordinateur se tait.
  async function guetter() {
    const n = maintenant();
    for (const p of [...d.pcs]) {
      if (p.silence || n - p.contact < (p.eteint ? SILENCE_ETEINT : SILENCE)) continue;
      const jours = Math.floor((n - p.contact) / JOUR);
      try {
        await ecrire(p, `Plus de nouvelles de « ${p.pc} » depuis ${jours} jours`, `Bonjour,\n\nLe filtre web de « ${p.pc} » n'a plus donné signe de vie depuis le ${date(p.contact)}.\n\nL'ordinateur est peut-être simplement éteint, en voyage ou sans internet. Il se peut aussi que le filtre ait été retiré sans qu'il ait pu te prévenir. Le mieux est de demander.\n\nTu n'auras pas d'autre mail tant qu'il se tait.`, `silence-${p.id}-${p.contact}`);
        p.silence = true; garder();
      } catch (e) { console.error("mail non parti", (e as Error).message); }
    }
  }

  const page = `<!doctype html><html lang="fr"><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><meta name="robots" content="noindex"><title>Ne plus être prévenu(e)</title>
<style>:root{color-scheme:light dark}body{font:18px/1.6 system-ui,sans-serif;max-width:34rem;margin:15vh auto;padding:0 1.25rem}button{font:inherit;font-weight:600;padding:.7rem 1.2rem;border-radius:8px;border:0;background:#17594a;color:#fff;cursor:pointer}</style>
<h1>Ne plus être prévenu(e) ?</h1><p id="t">Tu ne recevras plus de mail quand on touche au filtre de cet ordinateur.</p><button id="b">Ne plus rien recevoir</button>
<script>b.onclick=async()=>{b.disabled=true;const r=await fetch("/v1/refuser",{method:"POST",body:JSON.stringify({lien:location.hash.slice(1)})}).catch(()=>0);t.textContent=r&&r.ok?"C'est fait. Tu ne recevras plus rien.":"Cela n'a pas marché. Réessaie dans un instant.";b.hidden=r&&r.ok;b.disabled=false}</script></html>`;

  const actions: Record<string, (c: any) => any> = { "/v1/demande": demander, "/v1/confirmer": confirmer, "/v1/signal": signaler, "/v1/arreter": arreter, "/v1/refuser": refuser };
  let suite: Promise<unknown> = Promise.resolve(); // une demande à la fois : les données restent cohérentes
  async function repondre(q: Request): Promise<Response> {
    const chemin = new URL(q.url).pathname;
    const json = (code: number, v: unknown) => new Response(JSON.stringify(v), { status: code, headers: { "content-type": "application/json; charset=utf-8", "cache-control": "no-store" } });
    if (q.method === "GET" && chemin === "/arret") return new Response(page, { headers: { "content-type": "text/html; charset=utf-8", "referrer-policy": "no-referrer", "x-frame-options": "DENY" } });
    if (q.method === "GET" && chemin === "/sante") return json(200, { ok: true });
    const f = q.method === "POST" ? actions[chemin] : undefined;
    if (!f) return json(404, { erreur: "Rien ici." });
    try {
      const t = await q.text();
      if (t.length > 4096) throw new Refus(413, "Demande trop longue.");
      let c: any; try { c = JSON.parse(t); } catch { throw new Refus(400, "Demande illisible."); }
      if (!c || typeof c !== "object") throw new Refus(400, "Demande illisible.");
      const r = suite.then(() => f(c)); suite = r.catch(() => {});
      return json(200, await r);
    } catch (e) {
      if (e instanceof Refus) return json(e.code, { erreur: e.message });
      console.error("erreur", (e as Error).message);
      return json(502, { erreur: "Le mail n'a pas pu partir. Réessaie plus tard." });
    }
  }
  return { repondre, guetter, donnees: () => d };
}

function parResend(cle: string, de: string) {
  return async (c: Courrier) => {
    const r = await fetch("https://api.resend.com/emails", {
      method: "POST", headers: { authorization: `Bearer ${cle}`, "content-type": "application/json", "idempotency-key": c.cle },
      body: JSON.stringify({ from: de, to: [c.a], subject: c.objet, text: c.texte, html: `<div style="font:16px/1.6 sans-serif;max-width:36rem">${echapper(c.texte).replace(/https:\/\/\S+/g, (u) => `<a href="${u}">Ne plus être prévenu(e)</a>`).replace(/\n/g, "<br>")}</div>` }),
      signal: AbortSignal.timeout(15000),
    });
    if (!r.ok) throw new Error(`Resend ${r.status}`);
  };
}

function lancer() {
  const e = process.env, manque = ["RESEND_API_KEY", "EXPEDITEUR", "CLE_INSCRIPTION"].filter((k) => !e[k]);
  if (manque.length) { console.error("Variables manquantes : " + manque.join(", ")); process.exit(1); }
  const s = creer({ dossier: e.DOSSIER || "/data", cle: e.CLE_INSCRIPTION!, adresse: e.ADRESSE || `https://${e.RAILWAY_PUBLIC_DOMAIN}`, fuseau: e.FUSEAU, envoyer: parResend(e.RESEND_API_KEY!, e.EXPEDITEUR!) });
  createServer(async (q, r) => {
    const morceaux: Buffer[] = []; let n = 0;
    for await (const m of q) { n += m.length; if (n > 8192) { r.writeHead(413).end(); return; } morceaux.push(m as Buffer); }
    const rep = await s.repondre(new Request(`http://local${q.url}`, { method: q.method, body: q.method === "POST" ? Buffer.concat(morceaux).toString("utf8") : undefined }));
    r.writeHead(rep.status, Object.fromEntries(rep.headers)); r.end(await rep.text());
  }).listen(Number(e.PORT || 3000));
  setInterval(() => s.guetter(), 3600e3); s.guetter();
}
const principal = (import.meta as any).main ?? (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href); // Bun, puis Node
if (principal) lancer();
