import assert from "node:assert/strict";
import { mkdtempSync, readFileSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { test } from "node:test";
import { creer, type Courrier } from "./avertisseur.ts";

const J = 24 * 3600e3;
function banc() {
  const mails: Courrier[] = []; const dossier = mkdtempSync(join(tmpdir(), "av-")); const h = { t: Date.UTC(2026, 11, 23, 7), panne: false };
  const o = { dossier, cle: "cle-secrete", adresse: "https://a.test", maintenant: () => h.t, envoyer: async (c: Courrier) => { if (h.panne) throw new Error("panne"); mails.push(c); } };
  let s = creer(o);
  const poster = async (c: string, v: unknown) => { const r = await s.repondre(new Request("http://x/v1/" + c, { method: "POST", body: typeof v === "string" ? v : JSON.stringify(v) })); return { code: r.status, ...(await r.json()) }; };
  const inscrire = async (a = "ami@exemple.com") => {
    assert.equal((await poster("demande", { cle: "cle-secrete", destinataire: a, pc: "PC du bureau" })).code, 200);
    const code = mails.at(-1)!.texte.match(/[A-Z2-9]{5}-[A-Z2-9]{5}/)![0];
    return (await poster("confirmer", { destinataire: a, pc: "PC du bureau", code: code.toLowerCase() })).jeton as string;
  };
  return { mails, h, dossier, poster, inscrire, guetter: () => s.guetter(), relancer: () => { s = creer(o); } };
}

test("rien sans la clé, rien sans l'accord de la personne", async () => {
  const b = banc();
  assert.equal((await b.poster("demande", { cle: "x", destinataire: "a@b.com", pc: "P" })).code, 403);
  assert.equal((await b.poster("demande", { destinataire: "a@b.com", pc: "P" })).code, 403);
  for (const a of ["", "a", "a@b", "a@b.com,c@d.com", "a@b.com\nBcc: c@d.com", "<a@b.com>"]) assert.equal((await b.poster("demande", { cle: "cle-secrete", destinataire: a, pc: "P" })).code, 400, a);
  assert.equal(b.mails.length, 0);
  await b.poster("demande", { cle: "cle-secrete", destinataire: "a@b.com", pc: "P" });
  for (let i = 0; i < 12; i++) assert.equal((await b.poster("confirmer", { destinataire: "a@b.com", pc: "P", code: "AAAAAAAAAA" })).code, 403);
  const bon = b.mails[0].texte.match(/[A-Z2-9]{5}-[A-Z2-9]{5}/)![0];
  assert.equal((await b.poster("confirmer", { destinataire: "a@b.com", pc: "P", code: bon })).code, 403, "le bon code ne vaut plus après dix erreurs");
  assert.equal((await b.poster("signal", { jeton: "x.y", genre: "arret" })).code, 410);
});

test("un signal donne un mail, une seule fois, et survit à un redémarrage", async () => {
  const b = banc(), jeton = await b.inscrire(); const n = b.mails.length;
  b.relancer();
  for (let i = 0; i < 3; i++) assert.equal((await b.poster("signal", { jeton, genre: "arret", id: "1", quand: b.h.t - 3600e3 })).code, 200);
  assert.equal(b.mails.length, n + 1); const m = b.mails.at(-1)!;
  assert.equal(m.a, "ami@exemple.com"); assert.match(m.texte, /arrêté à la main/); assert.match(m.texte, /07:00/); assert.match(m.texte, /a\.test\/arret#/);
  assert.equal((await b.poster("signal", { jeton, genre: "<b>texte libre</b>" })).code, 400);
  assert.ok(!readFileSync(join(b.dossier, "avertisseur.json"), "utf8").includes(jeton.split(".")[1]), "le jeton n'est pas gardé en clair");
});

test("un mail qui échoue est redemandé au PC", async () => {
  const b = banc(), jeton = await b.inscrire(); const n = b.mails.length;
  b.h.panne = true; assert.equal((await b.poster("signal", { jeton, genre: "arret", id: "1" })).code, 502);
  b.h.panne = false; assert.equal((await b.poster("signal", { jeton, genre: "arret", id: "1" })).code, 200); assert.equal(b.mails.length, n + 1);
});

test("silence : 4 jours, ou 15 si l'ordinateur s'est éteint normalement ; un seul mail", async () => {
  const b = banc(), jeton = await b.inscrire(); const n = b.mails.length;
  b.h.t += 3.9 * J; await b.guetter(); assert.equal(b.mails.length, n);
  b.h.t += 0.2 * J; await b.guetter(); await b.guetter(); assert.equal(b.mails.length, n + 1); assert.match(b.mails.at(-1)!.objet, /Plus de nouvelles/);
  await b.poster("signal", { jeton, genre: "presence" }); await b.poster("signal", { jeton, genre: "extinction" });
  b.h.t += 14 * J; await b.guetter(); assert.equal(b.mails.length, n + 1);
  b.h.t += 2 * J; await b.guetter(); assert.equal(b.mails.length, n + 2);
});

test("limite par jour, mais le retrait passe toujours et clôt l'inscription", async () => {
  const b = banc(), jeton = await b.inscrire(); const n = b.mails.length;
  for (let i = 0; i < 20; i++) await b.poster("signal", { jeton, genre: "parefeu", id: "p" + i });
  assert.equal(b.mails.length, n + 8);
  await b.poster("signal", { jeton, genre: "secours", id: "s" }); assert.equal(b.mails.length, n + 9);
  b.h.t += 30 * J; await b.guetter(); assert.equal(b.mails.length, n + 9);
  assert.equal((await b.poster("signal", { jeton, genre: "presence" })).code, 410);
});

test("la personne peut se retirer, et changer de personne la prévient", async () => {
  const b = banc(); let jeton = await b.inscrire();
  const lien = b.mails.at(-1)!.texte.match(/#(\S+)/)![1];
  await b.poster("refuser", { lien: lien.slice(0, -1) + "x" }); assert.equal((await b.poster("signal", { jeton, genre: "presence" })).code, 200);
  await b.poster("refuser", { lien }); assert.equal((await b.poster("signal", { jeton, genre: "presence" })).code, 410);
  jeton = await b.inscrire(); await b.poster("arreter", { jeton }); assert.match(b.mails.at(-1)!.objet, /plus prévenu/);
});

test("demandes limitées, entrées bizarres refusées", async () => {
  const b = banc();
  for (let i = 0; i < 4; i++) assert.equal((await b.poster("demande", { cle: "cle-secrete", destinataire: "a@b.com", pc: "P" })).code, 200);
  assert.equal((await b.poster("demande", { cle: "cle-secrete", destinataire: "a@b.com", pc: "P" })).code, 429);
  for (const v of ["", "[", "null", "3", "x".repeat(5000)]) assert.ok([400, 413].includes((await b.poster("signal", v)).code));
  const m = banc(); await m.poster("demande", { cle: "cle-secrete", destinataire: "a@b.com", pc: "P\r\nBcc: x@y.z" }); assert.ok(!/[\r\n]/.test(m.mails[0].objet));
});
