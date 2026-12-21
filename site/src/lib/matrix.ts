// The zone matrix of a UniFi zone-based firewall and how fwcheck sees it: which lines of the desired state belong
// to a cell (source zone → destination zone), how many tests a cell results in and what a run found there.
import type { Desired, Expectation } from './desired.ts';
import type { PlanRow, RunRow, Status } from './output.ts';

/** How the names of a desired state map to zones */
export type Zoning = {
  /** zone of a network or device name, undefined for unknown names */
  zoneOf: (name: string) => string | undefined;
  gateway: string; // the zone of `gateway`, in UniFi "Gateway"
  internet: string; // the zone of `internet`, in UniFi "External"
};

export const GATEWAY = 'gateway';
export const INTERNET = 'internet';

/** The zone a from/to name of the desired state stands for */
export function zoneOfName(name: string, z: Zoning): string | undefined {
  if (name.startsWith('zone:')) return name.slice('zone:'.length);
  if (name === GATEWAY) return z.gateway;
  if (name === INTERNET) return z.internet;
  return z.zoneOf(name);
}

/** Zoning from the networks of a desired state; devices get their zone from `deviceZone` */
export function zoning(
  d: Desired,
  deviceZone: (name: string) => string | undefined,
  gateway: string,
  internet: string,
) {
  const networks = new Map(d.networks.map((n) => [n.name, n.zone]));
  return { zoneOf: (name: string) => networks.get(name) ?? deviceZone(name), gateway, internet } satisfies Zoning;
}

/** The lines of a desired state that belong to a cell of the matrix */
export function linesOfCell(expect: Expectation[], from: string, to: string, z: Zoning): Expectation[] {
  return expect.filter(
    (e) => e.from.some((n) => zoneOfName(n, z) === from) && e.to.some((n) => zoneOfName(n, z) === to),
  );
}

/** The cell of a line: "zone → zone" of its first source and target */
export function cellOfLine(e: Expectation, z: Zoning): string {
  return `${zoneOfName(e.from[0] ?? '', z) ?? '?'} → ${zoneOfName(e.to[0] ?? '', z) ?? '?'}`;
}

export type PairTests = { from: string; to: string; tests: number };
export type CellTests = { tests: number; pairs: PairTests[] };

/** Tests per cell, from the rows of a plan: one test per port and pair */
export function testsPerCell(rows: PlanRow[], z: Zoning): Map<string, CellTests> {
  const cells = new Map<string, CellTests>();
  for (const r of rows) {
    const key = `${zoneOfName(r.from, z) ?? '?'} → ${zoneOfName(r.to, z) ?? '?'}`;
    const cell = cells.get(key) ?? { tests: 0, pairs: [] };
    cells.set(key, cell);
    cell.tests += r.ports.length;
    const pair = cell.pairs.find((p) => p.from === r.from && p.to === r.to);
    if (pair) pair.tests += r.ports.length;
    else cell.pairs.push({ from: r.from, to: r.to, tests: r.ports.length });
  }
  return cells;
}

export type CellRun = { ok: number; fail: number; skip: number; status: Status; failed: RunRow[] };

/** Results per cell, from the rows of a run: FAIL if any test failed, skip if every test was skipped, else ok */
export function runPerCell(rows: RunRow[], z: Zoning): Map<string, CellRun> {
  const cells = new Map<string, CellRun>();
  for (const r of rows) {
    const key = `${zoneOfName(r.from, z) ?? '?'} → ${zoneOfName(r.to, z) ?? '?'}`;
    const cell = cells.get(key) ?? { ok: 0, fail: 0, skip: 0, status: 'ok', failed: [] };
    cells.set(key, cell);
    if (r.status === 'ok') cell.ok += r.ports.length;
    if (r.status === 'skip') cell.skip += r.ports.length;
    if (r.status === 'FAIL') {
      cell.fail += r.ports.length;
      cell.failed.push(r);
    }
    cell.status = cell.fail > 0 ? 'FAIL' : cell.ok === 0 ? 'skip' : 'ok';
  }
  return cells;
}
