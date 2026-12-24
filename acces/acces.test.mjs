// node --test acces/
import { test } from "node:test";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
import { createServer } from "node:http";
import { mkdtempSync, readFileSync, statSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { creer } from "./acces.ts";

const page = readFileSync(new URL("./page.html", import.meta.url), "utf8"), cle = "inscription-pour-les-essais-1234", sha = (s) => createHash("sha256").update(s).digest("hex");
const RID = "a".repeat(32), RID2 = "b".repeat(32), BOITE = "QUJDREVGR0hJSktMTU5PUA==";
async function banc(t, o = {}) {
  const dossier = o.dossier ?? mkdtempSync(join(tmpdir(), "acces-")), s = creer({ cle, page, dossier, attentePc: 300, attenteTel: 400, ...o });
  const h = createServer((q, r) => s.servir(q, r)); await new Promise((ok) => h.listen(0, "127.0.0.1", ok)); t.after(() => { h.closeAllConnections(); h.close(); });
  const base = `http://127.0.0.1:${h.address().port}`;
  const poster = async (c, corps, ip = "1.1.1.1", signal) => { const r = await fetch(base + c, { method: "POST", signal, headers: { "x-real-ip": ip }, body: typeof corps === "string" ? corps : JSON.stringify(corps) }); return [r.status, await r.json()]; };
  const pc = { jeton: "jeton-du-pc", telephone: "jeton-du-telephone" };
  [, { id: pc.id }] = await poster("/v1/pc/inscrire", { cle, jeton: sha(pc.jeton), telephone: sha(pc.telephone) });
  return { base, poster, pc, dossier, s };
}
test("aller et retour, dans l'ordre", async (t) => {
  const { poster, pc } = await banc(t), a = poster("/v1/pc/attendre", { id: pc.id, jeton: pc.jeton });
  await new Promise((ok) => setTimeout(ok, 50));
  const tel = poster("/v1/tel/demande", { id: pc.id, telephone: pc.telephone, rid: RID, boite: BOITE });
  assert.deepEqual(await a, [200, { demandes: [{ rid: RID, boite: BOITE }] }]);
  await poster("/v1/pc/repondre", { id: pc.id, jeton: pc.jeton, rid: RID, boite: BOITE + "" });
  assert.deepEqual(await tel, [200, { boite: BOITE }]);
});
test("PC éteint : réponse claire tout de suite", async (t) => {
  const { poster, pc } = await banc(t), d = Date.now(), [s, r] = await poster("/v1/tel/demande", { id: pc.id, telephone: pc.telephone, rid: RID, boite: BOITE });
  assert.equal(s, 503); assert.match(r.erreur, /éteint/); assert.ok(Date.now() - d < 200);
});
test("PC qui ne répond pas : la demande n'est pas gardée pour plus tard", async (t) => {
  const { poster, pc } = await banc(t); await poster("/v1/pc/attendre", { id: pc.id, jeton: pc.jeton });
  assert.equal((await poster("/v1/tel/demande", { id: pc.id, telephone: pc.telephone, rid: RID, boite: BOITE }))[0], 503);
  assert.deepEqual(await poster("/v1/pc/attendre", { id: pc.id, jeton: pc.jeton }), [200, { demandes: [] }]);
});
test("jetons : ni l'un ni l'autre ne sert à la place de l'autre, et les essais sont comptés", async (t) => {
  const { poster, pc } = await banc(t);
  assert.equal((await poster("/v1/pc/inscrire", { cle: "x", jeton: sha("a"), telephone: sha("b") }))[0], 403);
  assert.equal((await poster("/v1/pc/attendre", { id: pc.id, jeton: pc.telephone }))[0], 410);
  assert.equal((await poster("/v1/tel/demande", { id: pc.id, telephone: pc.jeton, rid: RID, boite: BOITE }))[0], 410);
  assert.equal((await poster("/v1/tel/demande", { id: pc.id, telephone: sha(pc.telephone), rid: RID, boite: BOITE }))[0], 410);
  for (let i = 0; i < 30; i++) await poster("/v1/pc/retirer", { id: pc.id, jeton: "x" + i }, "9.9.9.9");
  assert.equal((await poster("/v1/pc/retirer", { id: pc.id, jeton: pc.jeton }, "9.9.9.9"))[0], 429);
  assert.equal((await poster("/v1/pc/retirer", { id: pc.id, jeton: pc.jeton }, "8.8.8.8"))[0], 200);
  assert.equal((await poster("/v1/pc/attendre", { id: pc.id, jeton: pc.jeton }, "8.8.8.8"))[0], 410);
});
test("inscriptions limitées", async (t) => { const { poster } = await banc(t); let s; for (let i = 0; i < 20; i++) [s] = await poster("/v1/pc/inscrire", { cle, jeton: sha("a"), telephone: sha("b") }); assert.equal(s, 429); });
test("disque : des empreintes seulement, retrouvées au redémarrage", async (t) => {
  const a = await banc(t), f = join(a.dossier, "acces.json"), texte = readFileSync(f, "utf8");
  assert.ok(!texte.includes(a.pc.jeton) && !texte.includes(a.pc.telephone)); if (process.platform !== "win32") assert.equal(statSync(f).mode & 0o77, 0);
  const b = await banc(t, { dossier: a.dossier }); assert.equal((await b.poster("/v1/pc/attendre", { id: a.pc.id, jeton: a.pc.jeton }))[0], 200);
});
test("demandes tordues", async (t) => {
  const { poster, pc, base } = await banc(t);
  for (const c of ["", "[", "null", "3", '"a"']) assert.equal((await poster("/v1/tel/demande", c))[0], 400, c);
  for (const c of [{}, { id: { a: 1 } }, { id: ["x"], telephone: [] }]) assert.equal((await poster("/v1/tel/demande", c))[0], 410);
  assert.equal((await poster("/v1/tel/demande", { id: pc.id, telephone: pc.telephone, rid: "x", boite: BOITE }))[0], 400);
  assert.equal((await poster("/v1/pc/repondre", { id: pc.id, jeton: pc.jeton, rid: RID2, boite: "é" }))[0], 400);
  assert.equal((await poster("/v1/pc/repondre", "x".repeat(800_000)))[0], 413);
  assert.equal((await poster("/__proto__", {}))[0], 404);
  assert.equal((await fetch(base + "/constructor")).status, 404);
});
test("page : politique stricte, rien de l'extérieur", async (t) => {
  const { base } = await banc(t), r = await fetch(base + "/"), c = r.headers.get("content-security-policy");
  assert.match(c, /default-src 'none'/); assert.ok(!c.includes("unsafe")); assert.equal(r.headers.get("referrer-policy"), "no-referrer");
  assert.ok(!/(?:src|href)="https?:/.test(page)); assert.ok(!/ (?:style|on\w+)="/.test(page), "style ou geste dans une balise");
  assert.equal((await fetch(base + "/sante")).status, 200);
});
