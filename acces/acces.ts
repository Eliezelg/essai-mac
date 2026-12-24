// Accès par internet au filtre web : relie un téléphone à un PC sans rien savoir de ce qu'ils se disent.
// Sans dépendance, pour Bun (Railway Function) ou Node 22.18+.
//
// Le PC appelle ce service et attend. Le téléphone y dépose une boîte chiffrée avec une clé que seuls le PC et lui
// connaissent, le PC répond par une autre boîte. Rien de cela n'est écrit sur le disque. Le service garde seulement, pour
// chaque PC, un numéro tiré au hasard, deux empreintes de jetons et la date d'inscription.
//
// Variables :
//   CLE_INSCRIPTION  mot de passe d'inscription (32 caractères au hasard) : sans lui, personne ne peut inscrire de PC
//   DOSSIER          dossier durable (défaut /data)
//   PORT             port d'écoute
import { createHash, randomBytes, timingSafeEqual } from "node:crypto";
import { existsSync, mkdirSync, readFileSync, renameSync, writeFileSync } from "node:fs";
import { createServer, type IncomingMessage, type ServerResponse } from "node:http";
import { join } from "node:path";
import { pathToFileURL } from "node:url";

const MAX_PC = 20, MAX_FILE = 8, MAX_CORPS = 700_000;
const ATTENTE_PC = 25e3, ATTENTE_TEL = 20e3, ABSENT = 40e3; // un PC en marche rappelle toutes les 25 secondes
const FENETRE = 15 * 60e3, ERREURS = 30, DEMANDES = 600; // par adresse, sur un quart d'heure

type Pc = { id: string; jeton: string; telephone: string; depuis: number };
type Vie = { vu: number; file: { rid: string; boite: string }[]; attend: (() => void) | null; reponses: Map<string, (boite: string) => void> };
export type Options = { cle: string; page: string; dossier?: string; maintenant?: () => number; attentePc?: number; attenteTel?: number };

const sha = (s: string) => createHash("sha256").update(s).digest("hex");
const pareil = (a: string, b: string) => timingSafeEqual(Buffer.from(sha(a)), Buffer.from(sha(b)));
const texte = (x: unknown, forme: RegExp) => { if (typeof x !== "string" || !forme.test(x)) throw new Refus(400, "Demande illisible."); return x; };
const HEX64 = /^[0-9a-f]{64}$/, HEX32 = /^[0-9a-f]{32}$/, BOITE = /^[A-Za-z0-9+/]{16,}={0,2}$/;
class Refus extends Error { code: number; constructor(code: number, m: string) { super(m); this.code = code; } }

const ICONE = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 512 512"><rect width="512" height="512" fill="#17443a"/><g transform="translate(112 120) scale(4.5)"><path d="M4 54V16a28 28 0 0 1 56 0v38" fill="#f0c567" stroke="#b9d2c8" stroke-width="3"/><path d="M9 54V20a23 23 0 0 1 21.5-15.6V54zM55 54V20A23 23 0 0 0 33.5 4.4V54z" fill="#2d7a66"/></g></svg>`;
const APPLI = JSON.stringify({ name: "Filtre web à distance", short_name: "Filtre web", lang: "fr", start_url: "/", scope: "/", display: "standalone", background_color: "#f3f5f2", theme_color: "#17443a", icons: [{ src: "/icone.svg", sizes: "any", type: "image/svg+xml", purpose: "any" }] });

export function creer(o: Options) {
  const n = o.maintenant ?? Date.now, fichier = o.dossier ? join(o.dossier, "acces.json") : "";
  let pcs: Pc[] = [];
  if (fichier) { mkdirSync(o.dossier!, { recursive: true }); if (existsSync(fichier)) pcs = JSON.parse(readFileSync(fichier, "utf8")); }
  const garder = () => { if (fichier) { writeFileSync(fichier + ".tmp", JSON.stringify(pcs), { mode: 0o600 }); renameSync(fichier + ".tmp", fichier); } };
  const vies = new Map<string, Vie>();
  const vie = (id: string) => { let v = vies.get(id); if (!v) vies.set(id, (v = { vu: 0, file: [], attend: null, reponses: new Map() })); return v; };

  // Compte par adresse : assez pour un usage normal, trop peu pour deviner quoi que ce soit.
  const comptes = new Map<string, { fin: number; erreurs: number; demandes: number }>();
  const compte = (ip: string) => { const t = n(); let c = comptes.get(ip); if (!c || c.fin < t) { if (comptes.size > 5000) for (const [k, x] of comptes) if (x.fin < t) comptes.delete(k); comptes.set(ip, (c = { fin: t + FENETRE, erreurs: 0, demandes: 0 })); } return c; };

  function trouver(id: unknown, jeton: unknown, champ: "jeton" | "telephone") {
    const p = typeof id === "string" ? pcs.find((x) => x.id === id) : undefined;
    if (!p || typeof jeton !== "string" || !pareil(p[champ], sha(jeton))) throw new Refus(410, champ === "jeton" ? "Cet ordinateur n'est plus inscrit." : "Ce lien ne marche plus. Prends le nouveau sur l'ordinateur, dans Réglages, Accès par internet.");
    return p;
  }

  const actions: Record<string, (c: any, fini: AbortSignal) => any> = {
    "/v1/pc/inscrire": (c) => {
      if (!o.cle || typeof c.cle !== "string" || !pareil(c.cle, o.cle)) throw new Refus(403, "Cette adresse du serveur n'est pas la bonne.");
      if (pcs.length >= MAX_PC) throw new Refus(429, "Ce serveur a déjà trop d'ordinateurs.");
      const p = { id: randomBytes(16).toString("hex"), jeton: texte(c.jeton, HEX64), telephone: texte(c.telephone, HEX64), depuis: n() };
      pcs.push(p); garder(); return { id: p.id };
    },
    "/v1/pc/attendre": async (c, fini) => {
      const v = vie(trouver(c.id, c.jeton, "jeton").id);
      v.vu = n(); v.attend?.(); // une seule attente par PC : la nouvelle remplace l'ancienne
      if (!v.file.length) await new Promise<void>((ok) => {
        const fin = () => { clearTimeout(m); fini.removeEventListener("abort", fin); if (v.attend === fin) v.attend = null; ok(); };
        const m = setTimeout(fin, o.attentePc ?? ATTENTE_PC); fini.addEventListener("abort", fin); v.attend = fin;
      });
      if (fini.aborted) return {};
      v.vu = n(); return { demandes: v.file.splice(0) };
    },
    "/v1/pc/repondre": (c) => {
      const v = vie(trouver(c.id, c.jeton, "jeton").id), rid = texte(c.rid, HEX32), boite = texte(c.boite, BOITE);
      v.vu = n(); v.reponses.get(rid)?.(boite); return { ok: true };
    },
    "/v1/pc/retirer": (c) => { const p = trouver(c.id, c.jeton, "jeton"); pcs = pcs.filter((x) => x !== p); garder(); vies.get(p.id)?.attend?.(); vies.delete(p.id); return { ok: true }; },
    "/v1/tel/demande": async (c, fini) => {
      const p = trouver(c.id, c.telephone, "telephone"), v = vie(p.id), rid = texte(c.rid, HEX32), boite = texte(c.boite, BOITE);
      if (boite.length > 20_000) throw new Refus(413, "Demande trop longue.");
      if (!v.attend && n() - v.vu > ABSENT) throw new Refus(503, "L'ordinateur est éteint, en veille ou sans internet. Rien n'a été changé.");
      if (v.reponses.size >= MAX_FILE || v.reponses.has(rid)) throw new Refus(429, "Trop de demandes à la fois. Réessaie dans un instant.");
      const r = await new Promise<string>((ok) => {
        const fin = (b: string) => { clearTimeout(m); fini.removeEventListener("abort", rien); v.reponses.delete(rid); v.file = v.file.filter((x) => x.rid !== rid); ok(b); };
        const rien = () => fin(""), m = setTimeout(rien, o.attenteTel ?? ATTENTE_TEL);
        fini.addEventListener("abort", rien); v.reponses.set(rid, fin); v.file.push({ rid, boite }); v.attend?.();
      });
      if (!r) throw new Refus(503, "L'ordinateur n'a pas répondu à temps. Actualise pour voir si la demande a été faite.");
      return { boite: r };
    },
  };

  const script = /<script type="module">([\s\S]*?)<\/script>/.exec(o.page)?.[1] ?? "", style = /<style>([\s\S]*?)<\/style>/.exec(o.page)?.[1] ?? "";
  const h = (s: string) => `'sha256-${createHash("sha256").update(s).digest("base64")}'`;
  const communs = { "x-content-type-options": "nosniff", "referrer-policy": "no-referrer", "x-frame-options": "DENY", "strict-transport-security": "max-age=31536000", "x-robots-tag": "noindex, nofollow", "cross-origin-resource-policy": "same-origin", "cross-origin-opener-policy": "same-origin", "permissions-policy": "camera=(), microphone=(), geolocation=()" };
  const csp = `default-src 'none'; script-src ${h(script)}; style-src ${h(style)}; img-src 'self'; manifest-src 'self'; connect-src 'self'; form-action 'none'; base-uri 'none'; frame-ancestors 'none'`;
  const fichiers: Record<string, [string, string]> = { "/": ["text/html; charset=utf-8", o.page], "/icone.svg": ["image/svg+xml", ICONE], "/app.webmanifest": ["application/manifest+json", APPLI], "/robots.txt": ["text/plain", "User-agent: *\nDisallow: /\n"] };

  async function servir(q: IncomingMessage, r: ServerResponse) {
    const chemin = (q.url || "/").split("?")[0], c = compte(String(q.headers["x-real-ip"] || q.socket.remoteAddress || ""));
    const rendre = (code: number, v: unknown) => { if (!r.destroyed && !r.headersSent) r.writeHead(code, { ...communs, "content-type": "application/json; charset=utf-8", "cache-control": "no-store" }).end(JSON.stringify(v)); };
    if (q.method === "GET" || q.method === "HEAD") {
      if (chemin === "/sante") return rendre(200, { ok: true });
      const f = fichiers[chemin]; if (!f) return rendre(404, { erreur: "Rien ici." });
      r.writeHead(200, { ...communs, "content-security-policy": csp, "content-type": f[0], "cache-control": "no-cache" }).end(q.method === "HEAD" ? "" : f[1]); return;
    }
    const action = q.method === "POST" ? actions[chemin] : undefined; if (!action) return rendre(404, { erreur: "Rien ici." });
    if (c.erreurs >= ERREURS || ++c.demandes > DEMANDES) return rendre(429, { erreur: "Trop d'essais. Réessaie dans un quart d'heure." });
    const fini = new AbortController(); r.on("close", () => fini.abort());
    try {
      const m: Buffer[] = []; let taille = 0;
      for await (const x of q) { taille += x.length; if (taille <= MAX_CORPS) m.push(x as Buffer); else if (taille > 4 * MAX_CORPS) return void q.destroy(); } // lu jusqu'au bout pour pouvoir répondre
      if (taille > MAX_CORPS) throw new Refus(413, "Demande trop longue.");
      let corps: any; try { corps = JSON.parse(Buffer.concat(m).toString("utf8")); } catch { throw new Refus(400, "Demande illisible."); }
      if (!corps || typeof corps !== "object") throw new Refus(400, "Demande illisible.");
      rendre(200, await action(corps, fini.signal));
    } catch (e) {
      if (e instanceof Refus) { if (e.code === 410 || e.code === 403) c.erreurs++; return rendre(e.code, { erreur: e.message }); }
      console.error("erreur", (e as Error).message); rendre(500, { erreur: "Erreur du serveur." });
    }
  }
  return { servir, pcs: () => pcs };
}

/** Met le service en route avec les variables données. */
export function lancer(e: Record<string, string | undefined>) {
  if (!e.CLE_INSCRIPTION || e.CLE_INSCRIPTION.length < 24) throw new Error("CLE_INSCRIPTION manque, ou est trop courte.");
  const s = creer({ cle: e.CLE_INSCRIPTION, page: readFileSync(new URL("./page.html", import.meta.url), "utf8"), dossier: e.DOSSIER || "/data" });
  return createServer((q, r) => { s.servir(q, r); }).listen(Number(e.PORT || 3000), () => console.log("en route"));
}
if ((import.meta as any).main ?? (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href)) lancer(process.env); // Bun, puis Node
