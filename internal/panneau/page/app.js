const $ = (id) => document.getElementById(id);
let session = sessionStorage.getItem("session") || "";
let etat = null;
let journal = [];
let programmes = [];
const deplies = new Set(); // groupes dépliés dans la liste
let tri = "site";
let limite = 100;
let apresSecours = null;

const jeton = new URLSearchParams(location.hash.slice(1)).get("installation") || sessionStorage.getItem("jeton") || "";
if (jeton) { sessionStorage.setItem("jeton", jeton); if (location.hash.includes("installation=")) history.replaceState(null, "", location.pathname); }

class Refus extends Error { constructor(d) { super(d.erreur || "Une erreur est survenue."); Object.assign(this, d); } }

async function appel(methode, chemin, corps) {
  let r;
  try {
    r = await fetch("api/" + chemin, { method: methode, headers: { "X-Filtre-Web": "1", "X-Filtre-Session": session, ...(corps ? { "Content-Type": "application/json" } : {}) }, body: corps ? JSON.stringify(corps) : undefined });
  } catch { throw new Refus({ erreur: "Le filtre ne répond pas. Il redémarre peut-être : réessaie dans quelques secondes." }); }
  const d = await r.json().catch(() => ({}));
  if (!r.ok) throw new Refus(d);
  return d;
}

function garderSession(s) { session = s || ""; session ? sessionStorage.setItem("session", session) : sessionStorage.removeItem("session"); }

function dire(e) {
  if (!e.attente) return e.message;
  const m = Math.ceil(e.attente / 60);
  return `${e.message} Attends ${m > 1 ? m + " minutes" : "une minute"} avant de réessayer.`;
}

// ---- petites aides ----
function el(nom, props = {}, ...enfants) {
  const n = document.createElement(nom);
  for (const [k, v] of Object.entries(props)) {
    if (k.startsWith("on")) n.addEventListener(k.slice(2), v); else if (k in n && k !== "list") n[k] = v; else n.setAttribute(k, v);
  }
  n.append(...enfants.filter((x) => x !== null && x !== undefined && x !== ""));
  return n;
}
let minuterieAvis;
function aviser(t) { $("avis").textContent = t; clearTimeout(minuterieAvis); minuterieAvis = setTimeout(() => ($("avis").textContent = ""), 5000); }
const heure = (d) => new Date(d).toLocaleTimeString("fr", { hour: "2-digit", minute: "2-digit" });
function quand(d) {
  const x = new Date(d), n = new Date();
  if (x.toDateString() === n.toDateString()) return "à " + heure(x);
  const hier = new Date(n); hier.setDate(n.getDate() - 1);
  if (x.toDateString() === hier.toDateString()) return "hier à " + heure(x);
  return "le " + x.toLocaleDateString("fr", { day: "numeric", month: "long" });
}
function jusque(f) {
  const d = new Date(f), demain = new Date(); demain.setDate(demain.getDate() + 1);
  if (d.getHours() === 0 && d.getMinutes() === 0 && d - new Date() < 864e5) return "Ouvert jusqu'à minuit";
  return `Ouvert jusqu'à ${heure(d)}` + (d.toDateString() === new Date().toDateString() ? "" : d.toDateString() === demain.toDateString() ? " demain" : " le " + d.toLocaleDateString("fr", { day: "numeric", month: "long" }));
}
const nomSimple = (r) => r.replace(/^=/, "");
async function occupe(b, f) {
  if (b) { b.disabled = true; b.setAttribute("aria-busy", "true"); }
  try { return await f(); } finally { if (b) { b.disabled = false; b.removeAttribute("aria-busy"); } }
}

// ---- code ----
let enAttenteDuCode = null;
function demanderCode() {
  return new Promise((ok) => {
    enAttenteDuCode = ok;
    $("f-session").reset(); $("e-session").textContent = "";
    $("d-code").showModal(); $("f-session").code.focus();
  });
}
$("d-code").addEventListener("close", () => { const f = enAttenteDuCode; enAttenteDuCode = null; if (f) f(false); });
$("f-session").addEventListener("submit", (ev) => {
  ev.preventDefault();
  occupe(ev.submitter, async () => {
    try {
      garderSession((await appel("POST", "session", { code: ev.target.code.value })).session);
      const f = enAttenteDuCode; enAttenteDuCode = null;
      $("d-code").close(); if (f) f(true);
    } catch (e) { $("e-session").textContent = dire(e); ev.target.code.select(); }
  });
});
// Fait une action protégée : si le code n'a pas été donné, il est demandé, puis l'action repart. Rend false si on renonce.
async function proteger(f) {
  for (;;) {
    try { await f(); return true; } catch (e) {
      if (e.quoi !== "session") throw e;
      garderSession("");
      if (!(await demanderCode())) return false;
    }
  }
}
async function agir(f, reussite) {
  try { if (await proteger(f)) { if (reussite) aviser(reussite); await rafraichir(true); return true; } } catch (e) { aviser(dire(e)); }
  return false;
}
document.querySelectorAll("[data-ferme]").forEach((b) => b.addEventListener("click", () => b.closest("dialog").close()));

document.querySelectorAll("[data-oubli]").forEach((b) => b.addEventListener("click", () => { $("d-code").close(); $("f-oubli").reset(); $("e-oubli").textContent = ""; $("d-oubli").showModal(); }));
$("f-oubli").addEventListener("submit", (ev) => {
  ev.preventDefault(); const f = ev.target;
  if (f.nouveau.value !== f.encore.value) { $("e-oubli").textContent = "Les deux codes ne sont pas pareils."; return; }
  occupe(ev.submitter, async () => {
    try {
      const r = await appel("POST", "oubli", { secours: f.secours.value, nouveau: f.nouveau.value });
      garderSession(r.session); $("d-oubli").close(); montrerSecours(r.secours, () => allerA("journal"));
    } catch (e) { $("e-oubli").textContent = dire(e); }
  });
});

function confirmer(titre, texte, oui) {
  $("co-titre").textContent = titre; $("co-texte").textContent = texte; $("co-oui").textContent = oui;
  const d = $("d-confirme"); d.returnValue = ""; d.showModal();
  return new Promise((ok) => d.addEventListener("close", () => ok(d.returnValue === "ok"), { once: true }));
}

// ---- vues ----
const VUES = ["journal", "sites", "reglages", "installation", "secours", "message"];
function montrer(v) {
  document.body.dataset.vue = v;
  for (const x of VUES) $("v-" + x).hidden = x !== v;
  document.querySelectorAll(".onglets a").forEach((a) => (a.hash === "#" + v ? a.setAttribute("aria-current", "page") : a.removeAttribute("aria-current")));
}
function allerA(v) { if (location.hash === "#" + v) router(); else location.hash = v; }
function message(titre, texte, geste, f) {
  $("message-titre").textContent = titre; $("message-texte").textContent = texte;
  $("message-geste").hidden = !geste; $("message-geste").textContent = geste || ""; $("message-geste").onclick = f || null;
  montrer("message");
}

function router() {
  if (!etat || document.body.dataset.vue === "secours") return;
  if (etat.clos) {
    if (jeton) { montrer("installation"); return; }
    message("Par précaution, tout est fermé", "Les réglages du filtre ont été effacés ou modifiés en dehors du programme, et aucune bonne copie n'a été retrouvée. Ouvre Filtre web depuis le bureau pour choisir de nouveau le code et les sites : Windows demandera l'accord d'un administrateur. Windows et ses mises à jour continuent normalement."); return;
  }
  if (!etat.installe) {
    if (jeton) { montrer("installation"); return; }
    message("Le filtre attend son code", "Ouvre Filtre web depuis le bureau pour choisir le code administrateur et les sites ouverts : Windows demandera l'accord d'un administrateur. En attendant, rien n'est bloqué."); return;
  }
  if (!etat.actif) {
    message("Le filtre n'est pas encore en route", "Le code et les sites sont choisis. Rien n'est bloqué tant que tu ne l'as pas mis en route.", "Mettre le filtre en route", mettreEnRoute); return;
  }
  const [vue, detail] = location.hash.slice(1).split("/");
  montrer(["journal", "sites", "reglages"].includes(vue) ? vue : "journal");
  if (vue === "reglages") verifier();
  if (vue === "autoriser" && detail) { history.replaceState(null, "", "#journal"); proposer(decodeURIComponent(detail)); }
  if (vue === "journal" && !etat.session) $("f-entree").code.focus();
}
addEventListener("hashchange", async () => { await rafraichir(); router(); });

function dessinerPortail() {
  const p = $("portail"), pause = etat.pause_fin && new Date(etat.pause_fin) > new Date(), appr = etat.apprentissage?.en_cours;
  if (etat.clos) { p.dataset.porte = "fermee"; $("titre").textContent = "Le filtre s'est fermé"; $("sous-titre").textContent = "Aucun site ne s'ouvre dans les navigateurs."; document.title = "Filtre web"; return; }
  const veille = etat.actif && !pause && !appr;
  p.dataset.porte = veille ? "fermee" : "ouverte";
  const n = etat.sites.length;
  $("titre").textContent = !etat.actif ? "Installation du filtre web" : pause ? `Tout est ouvert jusqu'à ${heure(etat.pause_fin)}` : appr ? `Tout est ouvert jusqu'à ${heure(etat.apprentissage.fin)}` : "Le filtre est en route";
  $("sous-titre").textContent = !etat.actif ? "Rien n'est bloqué pour l'instant." : veille ? (n === 0 ? "Aucun site n'est ouvert." : n === 1 ? "Un site est ouvert, tout le reste est fermé." : `${n} sites sont ouverts, tout le reste est fermé.`) : "Le filtre se refermera tout seul.";
  $("pause").textContent = pause ? "Refermer maintenant" : "Tout ouvrir un moment"; $("pause").hidden = !!appr;
  $("verrouiller").hidden = !etat.session;
  document.title = veille || !etat.actif ? "Filtre web" : "Tout est ouvert · Filtre web";
}

$("pause").addEventListener("click", () => {
  if (etat.pause_fin) return agir(() => appel("DELETE", "pause"), "Le filtre est refermé.");
  $("d-pause").returnValue = ""; $("d-pause").showModal();
});
$("d-pause").addEventListener("close", () => { if ($("d-pause").returnValue === "ok") agir(() => appel("POST", "pause", { minutes: +$("f-pause").minutes.value })); });
$("verrouiller").addEventListener("click", async () => { await appel("DELETE", "session").catch(() => {}); garderSession(""); aviser("Verrouillé. Le code sera redemandé."); rafraichir(); });

// ---- autoriser un site, avec le code à chaque fois ----
let aAutoriser = "";
async function proposer(hote) {
  let p; try { p = await appel("GET", "portee?hote=" + encodeURIComponent(hote)); } catch (e) { return aviser(dire(e)); }
  aAutoriser = p.hote; $("f-autoriser").reset(); $("e-autoriser").textContent = ""; $("a-choix").hidden = p.ouvert; $("a-fait").hidden = !p.ouvert;
  $("a-titre").textContent = p.ouvert ? `${p.hote} est ouvert` : `${p.hote} est fermé`;
  $("a-fait").textContent = "Recharge la page du site."; $("a-fermer").textContent = p.ouvert ? "Fermer" : "Laisser fermé";
  $("a-portee").textContent = p.entier ? `Avec le code, tu ouvres tout ${p.nom} :` : `Avec le code, tu ouvres seulement ${p.nom} :`;
  $("d-autoriser").showModal(); if (!p.ouvert) $("f-autoriser").code.focus();
}
$("f-autoriser").addEventListener("submit", (ev) => {
  ev.preventDefault(); const f = ev.target, duree = ev.submitter?.value || "1h"; $("e-autoriser").textContent = "";
  occupe(ev.submitter, async () => {
    try {
      const r = await appel("POST", "autoriser", { hote: aAutoriser, duree, code: f.code.value });
      f.reset(); $("a-choix").hidden = true; $("a-fait").hidden = false; $("a-fermer").textContent = "Fermer";
      $("a-titre").textContent = `${r.nom} est ouvert`; $("a-fait").textContent = `${r.fin ? jusque(r.fin) : "Ouvert pour toujours"}. Recharge la page du site.`; rafraichir(true);
    } catch (e) { $("e-autoriser").textContent = dire(e); f.code.select(); }
  });
});

// ---- blocages ----
$("f-entree").addEventListener("submit", (ev) => {
  ev.preventDefault(); const f = ev.target; $("e-entree").textContent = "";
  occupe(ev.submitter, async () => {
    try { garderSession((await appel("POST", "session", { code: f.code.value })).session); f.reset(); await rafraichir(true); $("contenu").focus(); }
    catch (e) { $("e-entree").textContent = dire(e); f.code.select(); }
  });
});
const AIDES = {
  site: "Les adresses qu'on a voulu ouvrir. Le tri se fait d'après le nom : regarde aussi en arrière-plan si un site te manque.",
  element: "Ce que les pages et les navigateurs ont demandé tout seuls : images, scripts, connexions, extensions. Ouvre-les si un site autorisé s'affiche mal. Windows, ses mises à jour et tes autres programmes ne passent pas par le filtre : rien d'eux n'est bloqué.",
  mesure: "Statistiques et publicité, demandées en arrière-plan. Les sites marchent presque toujours sans.",
  programme: "Les navigateurs que le filtre ne sait pas trier n'ont pas internet du tout. En libérer un lui ouvre tous les sites : ne le fais que pour un programme pris pour un navigateur par erreur.",
  masque: "Les adresses que tu ne veux plus voir ici. Elles restent bloquées.",
};
const dansTri = (l, t) => (t === "masque" ? l.masque : !l.masque && l.genre === t);
const grouper = (l) => { const g = new Map(); for (const x of l) g.set(x.domaine, [...(g.get(x.domaine) || []), x]); return [...g]; };
function dessinerJournal() {
  const ouvert = etat.session; $("f-entree").hidden = ouvert; $("blocages").hidden = !ouvert; $("zone-cherche").hidden = !ouvert;
  if (!ouvert) return;
  const q = $("cherche").value.trim().toLowerCase();
  document.querySelectorAll("#tri button").forEach((b) => {
    const t = b.dataset.tri, l = journal.filter((x) => dansTri(x, t));
    b.setAttribute("aria-pressed", String(!q && t === tri)); b.querySelector("span").textContent = t === "programme" ? programmes.length : t === "site" || t === "masque" ? l.length : grouper(l).length;
  });
  $("aide-tri").textContent = q ? "" : AIDES[tri];
  let lignes, vide = tri === "site" ? "Aucun site bloqué pour l'instant." : tri === "programme" ? "Aucun programme n'est coupé d'internet." : "Rien ici pour l'instant.";
  if (q) { lignes = journal.filter((x) => x.hote.includes(q)).map(ligneJournal); vide = "Aucune adresse bloquée ne contient ce texte."; }
  else if (tri === "programme") lignes = programmes.map(ligneProgramme);
  else if (tri === "element" || tri === "mesure") lignes = grouper(journal.filter((x) => dansTri(x, tri))).map(([d, l]) => (l.length > 1 ? ligneGroupe(d, l) : ligneJournal(l[0])));
  else lignes = journal.filter((x) => dansTri(x, tri)).map(ligneJournal);
  $("plus").hidden = lignes.length <= limite;
  $("registre").replaceChildren(...(lignes.length ? lignes.slice(0, limite) : [el("li", { className: "vide" }, vide)]));
}
const compte = (n, d) => (n > 1 ? `${n} fois, la dernière ${quand(d)}` : `Une fois, ${quand(d)}`);
const ouvrir = (nom, domaines, duree) => agir(() => appel("POST", "sites", { nom, domaines, duree }), `${nom} est ouvert${duree === "1h" ? " pour une heure" : duree === "toujours" ? " pour toujours" : ""}. Recharge la page du site.`);
const bouton = (texte, aria, f, classe = "moyen") => el("button", { type: "button", className: classe, ariaLabel: aria, onclick: f }, texte);
function gestes(nom, domaines, autre) {
  return el("div", { className: "rangee" }, bouton("1 heure", `Débloquer ${nom} pour 1 heure`, () => ouvrir(nom, domaines, "1h")), bouton("Toujours", `Débloquer ${nom} pour toujours`, () => ouvrir(nom, domaines, "toujours")),
    autre ? bouton("Autre choix", `Autre choix pour ${nom}`, autre, "discret") : null);
}
const ouvertMaintenant = () => el("span", { className: "ouvert" }, "Ouvert maintenant");
function ligneJournal(l) {
  const infos = [compte(l.fois, l.derniere), (l.navigateurs || []).join(", "), l.pendant && l.genre !== "site" ? `pendant une visite de ${l.pendant}` : ""].filter(Boolean).join(" · ");
  const geste = l.masque ? el("div", { className: "rangee" }, bouton("Remettre dans la liste", `Remettre ${l.hote}`, () => agir(() => appel("POST", "masques", { hote: l.hote, masque: false }))))
    : l.ouvert ? ouvertMaintenant() : gestes(l.regle.replace(/^=/, ""), [l.regle], () => ouvrirDialogue(l));
  return el("li", {}, el("div", {}, el("strong", {}, l.hote), el("small", {}, infos)), geste);
}
// Un domaine et toutes ses adresses demandées en arrière-plan : un seul geste suffit.
function ligneGroupe(d, l) {
  const fois = l.reduce((n, x) => n + x.fois, 0), nav = [...new Set(l.flatMap((x) => x.navigateurs || []))].join(", "), pendant = [...new Set(l.map((x) => x.pendant).filter(Boolean))].slice(0, 3).join(", ");
  const infos = [compte(fois, l[0].derniere), nav, pendant ? `pendant une visite de ${pendant}` : ""].filter(Boolean).join(" · ");
  const fermes = l.filter((x) => !x.ouvert), regles = l[0].large ? fermes.map((x) => "=" + x.hote) : [d];
  const det = el("details", { open: deplies.has(d) }, el("summary", {}, `Voir les ${l.length} adresses`),
    el("ul", { className: "groupe" }, ...l.map((x) => el("li", {}, el("div", {}, x.hote, el("small", {}, compte(x.fois, x.derniere))), x.ouvert ? ouvertMaintenant() : bouton("Autre choix", `Autre choix pour ${x.hote}`, () => ouvrirDialogue(x), "discret")))));
  det.addEventListener("toggle", () => (det.open ? deplies.add(d) : deplies.delete(d)));
  return el("li", {}, el("div", {}, el("strong", {}, d), el("small", {}, infos)), fermes.length ? gestes(d, regles) : ouvertMaintenant(), det);
}
function ligneProgramme(p) {
  const regler = (corps, m) => agir(() => appel("POST", "programmes", { chemin: p.chemin, ...corps }), m);
  const liberer = async (duree) => { if (await confirmer(`Libérer ${p.nom} ?`, `Ce programme pourra ouvrir tous les sites, sans passer par le filtre${duree === "1h" ? ", pendant une heure" : ""}.`, "Libérer")) regler({ duree }, `${p.nom} a de nouveau internet.`); };
  return el("li", {}, el("div", {}, el("strong", {}, p.nom), el("small", {}, (p.ouvert ? (p.fin ? jusque(p.fin) : "Libre pour toujours") : p.en_cours ? "Coupé d'internet, en marche maintenant" : "Coupé d'internet") + " · " + p.chemin)),
    p.ouvert ? bouton("Couper", `Couper ${p.nom}`, () => regler({ fermer: true }, `${p.nom} n'a plus internet.`), "discret")
      : el("div", { className: "rangee" }, bouton("1 heure", `Libérer ${p.nom} pour 1 heure`, () => liberer("1h")), bouton("Toujours", `Libérer ${p.nom} pour toujours`, () => liberer("toujours"))));
}
$("tri").addEventListener("click", (ev) => { const b = ev.target.closest("button"); if (b) { tri = b.dataset.tri; limite = 100; $("cherche").value = ""; dessinerJournal(); rafraichir(true); } });
$("cherche").addEventListener("input", dessinerJournal);
$("plus").addEventListener("click", () => { limite += 200; dessinerJournal(); });

let aOuvrir = null;
function ouvrirDialogue(l) {
  aOuvrir = l; const f = $("f-ouvrir"); f.reset();
  const seul = l.hote === l.domaine;
  $("o-titre").textContent = `Débloquer ${l.hote}`;
  $("o-domaine").textContent = `Tout ${l.domaine}`; $("o-hote").textContent = `Seulement ${l.hote}`;
  f.portee.value = l.genre === "site" && !l.large ? "domaine" : "hote";
  $("o-large").hidden = !l.large; $("o-large").textContent = l.large ? `${l.domaine} est très vaste : l'ouvrir en entier ouvrirait beaucoup d'autres services.` : "";
  $("o-hote").closest("label").hidden = seul && !l.large; if (seul && !l.large) f.portee.value = "domaine";
  $("d-ouvrir").returnValue = ""; $("d-ouvrir").showModal();
}
$("d-ouvrir").addEventListener("close", () => {
  const r = $("d-ouvrir").returnValue, l = aOuvrir, f = $("f-ouvrir"), entier = f.portee.value === "domaine";
  if (!l) return;
  if (r === "masquer") agir(() => appel("POST", "masques", { hote: l.hote, masque: true }), `${l.hote} est masqué, et reste bloqué.`);
  if (r === "ok") ouvrir(entier ? l.domaine : l.hote, [entier ? l.domaine : "=" + l.hote], f.duree.value);
});

// ---- profils ----
const profil = (id = etat.profil) => etat.profils.find((p) => p.id === id);
const choixProfil = (p, coche, change) => el("li", {}, el("label", { className: "coche" }, el("input", { type: "radio", name: "profil", value: p.id, checked: coche, onchange: change }), el("span", {}, p.nom, el("small", {}, p.aide))));
let profilDessine = "";
function dessinerProfil() {
  $("t-sites").textContent = `Sites ouverts, profil ${profil().nom}`;
  if (profilDessine === etat.profil) return; // garder le choix en cours
  profilDessine = etat.profil; $("pr-changer").disabled = true;
  $("pr-liste").replaceChildren(...etat.profils.map((p) => choixProfil(p, p.id === etat.profil, () => ($("pr-changer").disabled = $("f-profil").profil.value === etat.profil))));
}
$("f-profil").addEventListener("submit", async (ev) => {
  ev.preventDefault(); const p = profil(ev.target.profil.value);
  if (p.id === etat.profil || !(await confirmer(`Passer au profil ${p.nom} ?`, `Les sites ouverts deviennent ceux du profil ${p.nom}. Ceux de ${profil().nom} sont gardés pour ton retour, sauf les ouvertures temporaires.`, "Changer de profil"))) return;
  occupe(ev.submitter, () => agir(() => appel("POST", "profil", { profil: p.id }), `Le profil ${p.nom} est en service.`));
});

// ---- sites ----
function dessinerSites() {
  const enEdition = document.querySelector("#sites details[open]");
  if (!enEdition) $("sites").replaceChildren(...(etat.sites.length ? etat.sites.map(ligneSite) : [el("li", { className: "vide" }, "Aucun site ouvert. Ajoute une adresse au-dessus.")]));
  const manquent = etat.modeles.filter((m) => profil().modeles.includes(m.id) && !etat.sites.some((s) => s.modele === m.id));
  $("modeles").hidden = !manquent.length;
  $("modeles").replaceChildren("Prêts à ouvrir avec leurs adresses annexes :", ...manquent.map((m) => el("button", { type: "button", className: "moyen", onclick: () => agir(() => appel("POST", "sites", { modele: m.id, duree: "toujours" }), `${m.nom} est ouvert.`) }, m.nom)));
}
function ligneSite(s) {
  const zone = el("textarea", { rows: Math.min(12, s.domaines.length + 1), spellcheck: false, value: s.domaines.join("\n") });
  const err = el("p", { className: "erreur", role: "alert" });
  const det = el("details", {}, el("summary", {}, s.domaines.length > 1 ? `Voir les ${s.domaines.length} adresses` : "Voir l'adresse"),
    el("form", { onsubmit: (ev) => { ev.preventDefault(); occupe(ev.submitter, async () => {
      try { err.textContent = ""; if (await proteger(() => appel("PUT", "sites/" + s.id, { nom: s.nom, domaines: zone.value.split("\n") }))) { det.open = false; aviser("Adresses enregistrées."); rafraichir(); } } catch (e) { err.textContent = dire(e); } }); } },
      el("label", {}, "Une adresse par ligne", zone), el("p", { className: "note" }, "exemple.com ouvre aussi ses sous-domaines. =exemple.com n'ouvre que cette adresse exacte."), err, el("div", { className: "rangee" }, el("button", { className: "moyen" }, "Enregistrer"))));
  det.addEventListener("toggle", () => { if (!det.open) dessinerSites(); });
  return el("li", {}, el("div", {}, el("strong", {}, s.nom), el("small", {}, s.fin ? jusque(s.fin) : "Toujours ouvert")),
    el("button", { type: "button", className: "discret", ariaLabel: `Fermer ${s.nom}`, onclick: async () => { if (await confirmer(`Fermer ${s.nom} ?`, "Le site sera bloqué tout de suite.", "Fermer le site")) agir(() => appel("DELETE", "sites/" + s.id), `${s.nom} est fermé.`); } }, "Fermer"), det);
}
$("ajout").addEventListener("submit", (ev) => {
  ev.preventDefault(); const f = ev.target; $("e-ajout").textContent = "";
  occupe(ev.submitter, async () => {
    try { if (await proteger(() => appel("POST", "sites", { domaines: [f.adresse.value.trim()], duree: f.duree.value }))) { aviser(`${f.adresse.value.trim()} est ouvert.`); f.reset(); await rafraichir(); } }
    catch (e) { $("e-ajout").textContent = dire(e).replace(/^\S+ : /, ""); f.adresse.focus(); }
  });
});

// ---- apprentissage ----
let choixDessine = false;
function dessinerApprentissage() {
  const a = etat.apprentissage;
  $("appr-debut").hidden = !!a; $("appr-cours").hidden = !a?.en_cours; $("appr-choix").hidden = !a || a.en_cours;
  if (a?.en_cours) { $("appr-texte").textContent = `Tout est ouvert jusqu'à ${heure(a.fin)}. Visite ${a.nom} dans un autre onglet. ${a.combien} adresse${a.combien > 1 ? "s" : ""} relevée${a.combien > 1 ? "s" : ""}.`; choixDessine = false; }
  if (!a) choixDessine = false;
  if (!a || a.en_cours || choixDessine) return;
  if (!etat.session && a.combien) {
    $("appr-liste").replaceChildren(el("li", {}, bouton(`Entrer le code pour voir les ${a.combien} adresses`, "", async () => { if (await demanderCode()) rafraichir(true); }))); return;
  }
  choixDessine = true;
  const groupes = new Map();
  for (const r of a.releves) groupes.set(r.domaine, [...(groupes.get(r.domaine) || []), r]);
  $("appr-liste").replaceChildren(...(groupes.size ? [...groupes].map(([d, l]) => {
    const mesure = l.every((r) => r.genre === "mesure"), large = !!l[0].large, entier = !large && (l.length >= 3 || l.some((r) => r.genre === "site"));
    const utiles = l.filter((r) => r.genre !== "mesure" || mesure);
    const google = l.some((r) => /^(www\.)?google\./.test(r.hote));
    const c = el("input", { type: "checkbox", checked: !mesure && !google }); c.dataset.regles = JSON.stringify(entier ? [d] : utiles.map((r) => "=" + r.hote));
    const detail = google ? "Ouvrirait aussi la recherche Google" : mesure ? "Statistiques ou publicité" : entier ? "Tout le domaine" : utiles.map((r) => r.hote).join(", ");
    return el("li", {}, el("label", { className: "coche" }, c, el("span", {}, d, el("small", {}, detail))));
  }) : [el("li", {}, "Aucune nouvelle adresse n'a été appelée. Le site était peut-être déjà ouvert.")]));
}
$("appr-form").addEventListener("submit", (ev) => {
  ev.preventDefault(); const f = ev.target; $("e-appr").textContent = "";
  if (!f.nom.value.trim()) { $("e-appr").textContent = "Donne un nom au site."; f.nom.focus(); return; }
  agir(() => appel("POST", "apprentissage", { nom: f.nom.value, minutes: +f.minutes.value })).then((ok) => ok && f.reset());
});
$("appr-fin").addEventListener("click", () => agir(() => appel("DELETE", "apprentissage")));
$("appr-oubli").addEventListener("click", () => agir(() => appel("DELETE", "apprentissage?oublier=1"), "Rien n'a été gardé."));
$("appr-choix").addEventListener("submit", async (ev) => {
  ev.preventDefault(); $("e-choix").textContent = "";
  const domaines = [...document.querySelectorAll("#appr-liste input:checked")].flatMap((c) => JSON.parse(c.dataset.regles));
  if (!domaines.length) { $("e-choix").textContent = "Coche au moins une adresse, ou choisis « Ne rien garder »."; return; }
  agir(() => appel("POST", "apprentissage/garder", { nom: etat.apprentissage.nom, domaines }), `${etat.apprentissage.nom} est ouvert.`);
});

// ---- réglages ----
const SIGNES = { ok: "M4 12.5l5 5L20 6.5", attention: "M12 4v10M12 19v.5", echec: "M6 6l12 12M18 6L6 18" };
const MOTS = { ok: "En ordre", attention: "À savoir", echec: "Problème" };
async function verifier() {
  const points = await appel("GET", "verification");
  $("points").replaceChildren(...points.map((p) => point(p.etat, p.nom, p.detail)));
}
$("f-code").addEventListener("submit", (ev) => {
  ev.preventDefault(); const f = ev.target; $("e-code").textContent = "";
  if (f.nouveau.value !== f.encore.value) { $("e-code").textContent = "Les deux nouveaux codes ne sont pas pareils."; return; }
  occupe(ev.submitter, async () => {
    try { if (await proteger(async () => garderSession((await appel("POST", "code", { ancien: f.ancien.value, nouveau: f.nouveau.value })).session))) { f.reset(); aviser("Le code est changé."); rafraichir(); } } catch (e) { $("e-code").textContent = dire(e); }
  });
});
$("b-secours").addEventListener("click", async () => {
  let s; try { if (await proteger(async () => { s = (await appel("POST", "secours")).secours; })) montrerSecours(s, () => allerA("reglages")); } catch (e) { aviser(dire(e)); }
});
$("b-vider").addEventListener("click", async () => { if (await confirmer("Vider le journal ?", "Toutes les adresses notées seront effacées. Les sites ouverts ne changent pas.", "Vider")) agir(() => appel("DELETE", "journal"), "Le journal est vide."); });
$("b-retrait").addEventListener("click", () => { $("f-retrait").reset(); $("e-retrait").textContent = ""; $("d-retrait").showModal(); });
let parti = false;
$("f-retrait").addEventListener("submit", (ev) => {
  ev.preventDefault();
  occupe(ev.submitter, async () => {
    const code = ev.target.code.value;
    try {
      if (!etat.session) garderSession((await appel("POST", "session", { code })).session);
      await appel("POST", "desinstallation", { code });
      parti = true; $("d-retrait").close(); garderSession("");
      $("portail").dataset.porte = "ouverte"; $("titre").textContent = "Au revoir"; $("sous-titre").textContent = "Plus rien n'est bloqué.";
      message("Le filtre est retiré", "Ferme puis rouvre tes navigateurs. Les derniers fichiers s'effacent dans quelques secondes.");
    } catch (e) { $("e-retrait").textContent = dire(e); }
  });
});

// ---- personne prévenue ----
const SIGNAUX = {
  arret: ["attention", "Service arrêté à la main"], coupure: ["attention", "Programme coupé de force, puis relancé"],
  navigateurs: ["attention", "Réglages des navigateurs modifiés, puis remis"], parefeu: ["attention", "Règle du pare-feu retirée, puis remise"],
  reglages: ["attention", "Fichiers du filtre modifiés ou effacés, puis repris"], miseajour: ["ok", "Filtre mis à jour"], codechange: ["ok", "Code administrateur changé"],
  codeoublie: ["ok", "Nouveau code choisi avec le code de secours"], essai: ["ok", "Mail d'essai"], secours: ["echec", "Fichier de secours lancé"], desinstalle: ["ok", "Désinstallé avec le code"],
};
function point(etatPoint, nom, detail) {
  const li = el("li", { className: etatPoint });
  li.innerHTML = `<svg viewBox="0 0 24 24" aria-hidden="true"><path d="${SIGNES[etatPoint] || SIGNES.attention}"/></svg>`;
  li.append(el("span", {}, el("span", { className: "lecteur" }, MOTS[etatPoint] + " : "), nom), el("small", {}, detail));
  return li;
}
function dessinerAlerte() {
  const a = etat.alerte, p = a.personne, d = a.demande;
  $("al-personne").hidden = !p; $("al-debut").hidden = !!p && !p.perdu || !!d; $("f-accord").hidden = !d;
  if (p) {
    $("al-qui").textContent = p.perdu ? `${p.destinataire} ne veut plus recevoir de mail. Choisis quelqu'un d'autre.` : `${p.destinataire} reçoit un mail si on touche au filtre de « ${p.pc} ».`;
    $("al-contact").textContent = p.perdu ? "" : a.en_attente ? `${a.en_attente > 1 ? a.en_attente + " signaux attendent" : "Un signal attend"} de pouvoir partir.` : a.contact ? `Dernier échange avec l'avertisseur ${quand(a.contact)}.` : "Pas encore d'échange avec l'avertisseur depuis le démarrage.";
    $("al-essai").hidden = p.perdu;
  }
  if (d) $("al-attente").textContent = `Un mail est parti à ${d.destinataire}. Si cette personne est d'accord, elle te donnera un code.`;
  $("historique").replaceChildren(...(a.historique.length ? a.historique.map((s) => { const [e, t] = SIGNAUX[s.genre] || ["attention", s.genre]; const q = quand(s.quand); return point(e, t, q[0].toUpperCase() + q.slice(1)); }) : [el("li", { className: "vide" }, "Rien à signaler.")]));
}
$("f-alerte").addEventListener("submit", (ev) => {
  ev.preventDefault(); const f = ev.target; $("e-alerte").textContent = "";
  occupe(ev.submitter, async () => {
    try { if (await proteger(() => appel("POST", "alerte/demande", { relais: f.relais.value, destinataire: f.destinataire.value, pc: f.pc.value }))) { await rafraichir(); $("f-accord").code.focus(); } } catch (e) { $("e-alerte").textContent = dire(e); }
  });
});
$("f-accord").addEventListener("submit", (ev) => {
  ev.preventDefault(); const f = ev.target; $("e-accord").textContent = "";
  occupe(ev.submitter, async () => {
    try { if (await proteger(() => appel("POST", "alerte/confirmation", { code: f.code.value }))) { f.reset(); $("f-alerte").reset(); aviser("C'est en place."); await rafraichir(); } } catch (e) { $("e-accord").textContent = dire(e); }
  });
});
$("al-essai").addEventListener("click", (ev) => occupe(ev.currentTarget, () => agir(() => appel("POST", "alerte/essai"), "Le mail d'essai est parti.")));
$("al-fin").addEventListener("click", async () => { if (await confirmer("Ne plus prévenir cette personne ?", "Elle recevra un dernier mail qui le lui dit.", "Ne plus prévenir")) agir(() => appel("DELETE", "alerte"), "Plus personne n'est prévenu."); });

// ---- accès par internet ----
function dessinerDistance() {
  const d = etat.distance;
  $("distance").hidden = !d.possible; $("f-distance").hidden = d.actif; $("di-adresse").hidden = d.pret; $("di-gestes").hidden = !d.actif;
  $("di-etat").textContent = !d.actif ? "" : d.relie ? "En place, et relié au serveur maintenant." : d.panne ? `En place, mais pas relié : ${d.panne} Le filtre continue avec ses réglages.` : "En place, connexion en cours.";
  $("di-actions").hidden = !d.actions.length;
  $("di-liste").replaceChildren(...d.actions.slice(0, 20).map((a) => { const q = quand(a.quand); return point(a.refus ? "attention" : "ok", a.quoi, `${q[0].toUpperCase() + q.slice(1)}, ${a.appareil}`); }));
}
async function montrerLien() {
  let r; if (!(await proteger(async () => { r = await appel("GET", "distance"); }))) return;
  $("l-lien").textContent = r.lien; $("l-carre").setAttribute("viewBox", `0 0 ${r.taille} ${r.taille}`);
  $("l-carre").innerHTML = `<path shape-rendering="crispEdges" d="${r.trace}"/>`; $("d-lien").showModal();
}
$("d-lien").addEventListener("close", () => { $("l-lien").textContent = ""; $("l-carre").replaceChildren(); });
$("l-copier").addEventListener("click", async () => { try { await navigator.clipboard.writeText($("l-lien").textContent); aviser("Le lien est copié."); } catch { aviser("Sélectionne le lien et copie-le."); } });
$("f-distance").addEventListener("submit", (ev) => {
  ev.preventDefault(); const f = ev.target; $("e-distance").textContent = "";
  occupe(ev.submitter, async () => { try { if (await proteger(() => appel("POST", "distance", { adresse: f.adresse.value }))) { f.reset(); await rafraichir(); await montrerLien(); } } catch (e) { $("e-distance").textContent = dire(e); } });
});
$("di-voir").addEventListener("click", (ev) => occupe(ev.currentTarget, () => montrerLien().catch((e) => aviser(dire(e)))));
$("di-changer").addEventListener("click", async () => { if (await confirmer("Changer le lien ?", "L'ancien lien ne marchera plus, sur aucun appareil. Il faudra scanner le nouveau.", "Changer le lien")) try { if (await proteger(() => appel("POST", "distance", { adresse: "" }))) { await rafraichir(); await montrerLien(); } } catch (e) { aviser(dire(e)); } });
$("di-couper").addEventListener("click", async () => { if (await confirmer("Couper l'accès par internet ?", "Plus personne ne pourra ouvrir ou fermer de site à distance.", "Couper l'accès")) agir(() => appel("DELETE", "distance"), "L'accès par internet est coupé."); });

// ---- installation ----
function dessinerInstallation() {
  if ($("inst-modeles").childElementCount) return;
  $("inst-profils").replaceChildren(...etat.profils.map((p) => choixProfil(p, p.id === etat.profil, () => proposerSites(p))));
  proposerSites(profil());
}
function proposerSites(p) {
  $("inst-modeles").replaceChildren(...etat.modeles.filter((m) => p.modeles.includes(m.id)).map((m) => el("li", {}, el("label", { className: "coche" }, el("input", { type: "checkbox", name: "modele", value: m.id, checked: true }), el("span", {}, m.nom, el("small", {}, m.aide))))));
}
$("f-inst").addEventListener("submit", (ev) => {
  ev.preventDefault(); const f = ev.target; $("e-inst").textContent = "";
  if (f.code.value !== f.encore.value) { $("e-inst").textContent = "Les deux codes ne sont pas pareils."; f.encore.focus(); return; }
  occupe(ev.submitter, async () => {
    try {
      const r = await appel("POST", "installation", { jeton, code: f.code.value, profil: f.profil.value, modeles: [...f.querySelectorAll("[name=modele]:checked")].map((c) => c.value), sites: f.autres.value.split("\n") });
      garderSession(r.session); f.reset(); montrerSecours(r.secours, mettreEnRoute, "Mettre le filtre en route");
    } catch (e) { $("e-inst").textContent = dire(e); }
  });
});
function montrerSecours(code, suite, geste = "Continuer") { apresSecours = suite; $("secours").textContent = code; $("note").checked = false; $("secours-ok").disabled = true; $("secours-ok").textContent = geste; montrer("secours"); }
$("note").addEventListener("change", () => ($("secours-ok").disabled = !$("note").checked));
$("secours-ok").addEventListener("click", () => { $("secours").textContent = ""; document.body.dataset.vue = "attente"; const f = apresSecours; apresSecours = null; f(); });
async function mettreEnRoute() {
  const ok = await agir(() => appel("POST", "activer"), "Le filtre est en route. Ferme puis rouvre tes navigateurs.");
  if (ok) { sessionStorage.removeItem("jeton"); allerA("journal"); } else router();
}

// ---- rafraîchissement ----
async function rafraichir(force) {
  if (parti) return;
  try {
    etat = await appel("GET", "etat"); if (!etat.session) garderSession("");
    if (!etat.session) journal = programmes = [];
    else if (force || document.body.dataset.vue === "journal" && !document.hidden) [journal, programmes] = await Promise.all([appel("GET", "journal"), appel("GET", "programmes")]);
  } catch (e) { if (!etat) { $("sous-titre").textContent = dire(e); } return; }
  dessinerPortail(); dessinerInstallation(); dessinerProfil(); dessinerSites(); dessinerApprentissage(); dessinerDistance(); dessinerAlerte(); $("version").textContent = "Filtre web, version " + etat.version;
  if (force || !document.activeElement?.closest?.("#registre")) dessinerJournal();
}
(async function battre() {
  const premier = !etat;
  await rafraichir();
  if (etat && (premier || etat.clos && !["message", "installation", "secours"].includes(document.body.dataset.vue))) router();
  setTimeout(battre, document.hidden ? 10000 : 3000);
})();
