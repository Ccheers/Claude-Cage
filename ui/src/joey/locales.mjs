// Cage-Joey strings are kept out of the upstream catalogs in ../locales so
// upstream translation updates rebase without conflicts. Each file here holds
// only the keys the fork adds; upstream keys win if both define one (the fork
// locale test fails then, so the duplicate gets deleted here).
const catalogs = import.meta.glob("./locales/*.json", { import: "default" });

export async function withJoeyMessages(active, upstream) {
  const load = catalogs[`./locales/${active}.json`];
  return load ? { ...(await load()), ...upstream } : upstream;
}
