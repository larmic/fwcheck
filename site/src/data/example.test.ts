// Guard: the views of the example cannot contradict each other. The UniFi matrix and its policies (example.ts) must
// say the same as the YAML; the plan and the run (written by fwcheck itself) must add up in the matrix.
import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { cellOfLine, linesOfCell } from '../lib/matrix.ts';
import {
  MATRIX,
  POLICIES,
  RESULTS,
  SNAPSHOT_DIR,
  SNAPSHOT_FILES,
  SUBNET,
  TESTS,
  ZONES,
  ZONING,
  cellKey,
  desired,
  draft,
  hostIn,
  plan,
  review,
  run,
  zonesWithNetworks,
  type Zone,
} from './example.ts';

const networksIn = (zone: string) => desired.networks.filter((n) => n.zone === zone);
const targetOf = (zone: Zone) => (zone === 'Gateway' ? 'gateway' : zone === 'External' ? 'internet' : `zone:${zone}`);
/** Can fwcheck test the cell? Only from zones with networks, to the gateway, the internet or another network */
const testable = (from: Zone, to: Zone) =>
  networksIn(from).length > 0 &&
  (to === 'Gateway' || to === 'External' || networksIn(to).length > (from === to ? 1 : 0));

describe('the UniFi matrix and the YAML agree', () => {
  for (const from of ZONES)
    for (const to of ZONES)
      it(`${from} → ${to}`, () => {
        const zoneLines = desired.expect.filter(
          (e) => e.from.join() === `zone:${from}` && e.to.join() === targetOf(to) && e.ports.length === 0,
        );
        if (!testable(from, to)) {
          expect(zoneLines).toEqual([]);
          return;
        }
        expect(zoneLines).toHaveLength(1);
        // Allow Return lets only answers through: new connections are blocked
        expect(zoneLines[0]!.allow, `line ${zoneLines[0]!.line}`).toBe(MATRIX[from][to] === 'allow');
      });

  it('every policy is a line in its cell, with its port', () => {
    for (const p of POLICIES) {
      const lines = linesOfCell(desired.expect, p.srcZone, p.dstZone, ZONING).filter((e) => e.ports.length > 0);
      const ports = p.protocol.split('/').map((proto) => `${proto.toLowerCase()}/${p.dstPort}`);
      expect(
        lines.some((e) => e.allow === (p.action === 'Allow') && e.ports.join() === ports.join()),
        p.name,
      ).toBe(true);
    }
  });

  it('every line belongs to a cell of the matrix', () => {
    for (const e of desired.expect) {
      const [from, to] = cellOfLine(e, ZONING).split(' → ');
      expect(ZONES, `line ${e.line}`).toContain(from);
      expect(ZONES, `line ${e.line}`).toContain(to);
    }
  });

  it('the draft and the reviewed file differ only by the why of one line', () => {
    const withoutWhy = (e: { from: string[]; to: string[]; ports: string[]; allow: boolean }) => ({
      from: e.from,
      to: e.to,
      ports: e.ports,
      allow: e.allow,
    });
    expect(draft.expect.map(withoutWhy)).toEqual(desired.expect.map(withoutWhy));
    expect(review.filter((l) => l.op === 'del')).toHaveLength(1);
    expect(review.filter((l) => l.op === 'add').map((l) => l.text.trim())).toEqual([
      expect.stringContaining('to: nas'),
      'why: TV streams from the NAS }',
    ]);
  });
});

describe('the example network', () => {
  it('has a subnet per network that matches its VLAN (the checker is .5 there, as in site_example_test.go)', () => {
    expect(Object.keys(SUBNET).sort()).toEqual(desired.networks.map((n) => n.name).sort());
    for (const n of desired.networks) expect(hostIn(n.name, 5)).toBe(`10.0.${n.vlan}.5`);
  });
  it('has the device nas in Home and two UniFi devices in Management, at the addresses site_example_test.go simulates', () => {
    expect(desired.devices.map((d) => [d.name, d.addresses])).toEqual([
      ['nas', ['10.0.10.20']],
      ['switch-office', ['10.0.1.2']],
      ['ap-living-room', ['10.0.1.3']],
    ]);
    expect(ZONING.zoneOf('nas')).toBe('Internal');
    expect(ZONING.zoneOf('switch-office')).toBe('Management');
    expect(ZONING.zoneOf('nobody')).toBeUndefined();
  });
  it('only zones with networks are sources', () => {
    expect(zonesWithNetworks()).toEqual(['Internal', 'Hotspot', 'IoT', 'Management']);
  });
});

describe('plan and run add up in the matrix', () => {
  const sum = (m: Map<string, { tests: number }>) => [...m.values()].reduce((s, c) => s + c.tests, 0);

  it('every test of the plan lands in a testable cell', () => {
    expect(sum(TESTS)).toBe(plan.tests);
    for (const key of TESTS.keys()) {
      const [from, to] = key.split(' → ') as [Zone, Zone];
      expect(testable(from, to), key).toBe(true);
    }
  });
  it('every testable cell has tests', () => {
    for (const from of ZONES)
      for (const to of ZONES)
        if (testable(from, to)) expect(TESTS.get(cellKey(from, to))?.tests, `${from} → ${to}`).toBeGreaterThan(0);
  });
  it('the run has the counts of its header and exactly one failed cell', () => {
    const cells = [...RESULTS.values()];
    expect(cells.reduce((s, c) => s + c.ok + c.fail + c.skip, 0)).toBe(run.tests);
    expect(cells.reduce((s, c) => s + c.fail, 0)).toBe(run.failed);
    expect(cells.reduce((s, c) => s + c.skip, 0)).toBe(run.skipped);
    expect([...RESULTS].filter(([, c]) => c.status === 'FAIL').map(([k]) => k)).toEqual(['IoT → Internal']);
    expect(run.tests).toBe(plan.tests);
  });
});

// The snapshot is the input of fwcheck draft in ../site_example_test.go; the matrix and the policy table are how UniFi
// shows the same data. They must agree, or the page would show a matrix the draft did not come from.
describe('the UniFi view and the snapshot agree', () => {
  const dir = join(import.meta.dirname, '../example/snapshot', SNAPSHOT_DIR.split('/').at(-1)!);
  const json = <T>(file: string) => JSON.parse(readFileSync(join(dir, file), 'utf8')) as T;
  type Filter = {
    networkFilter?: { networkIds: string[] };
    ipAddressFilter?: { items: { value: string }[] };
    portFilter?: { items: { value: number }[] };
  };
  type SnapshotPolicy = {
    name: string;
    index: number;
    action: { type: string };
    source: { zoneId: string; trafficFilter?: Filter };
    destination: { zoneId: string; trafficFilter?: Filter };
    ipProtocolScope: { protocolFilter?: { protocol?: { name: string }; preset?: { name: string } } };
    connectionStateFilter?: string[];
    metadata: { origin: string };
  };
  const zones = new Map(json<{ id: string; name: string }[]>('zones.json').map((z) => [z.id, z.name]));
  const networks = new Map(json<{ id: string; name: string }[]>('networks.json').map((n) => [n.id, n.name]));
  const policies = json<SnapshotPolicy[]>('policies.json');
  const pair = (p: SnapshotPolicy) => `${zones.get(p.source.zoneId)} → ${zones.get(p.destination.zoneId)}`;

  it('has the files the page lists', () => {
    expect(readdirSync(dir).sort()).toEqual(SNAPSHOT_FILES.map((f) => f.name).sort());
  });
  it('has the action of every cell: the catch-all rule, and Allow Return if answers are let back in', () => {
    for (const from of ZONES)
      for (const to of ZONES) {
        const own = policies.filter((p) => pair(p) === cellKey(from, to) && p.metadata.origin === 'SYSTEM_DEFINED');
        const all = own.find((p) => p.index === 2147483647);
        const returns = own.some((p) => p.connectionStateFilter?.includes('ESTABLISHED'));
        const action = !all ? 'none' : all.action.type === 'ALLOW' ? 'allow' : returns ? 'return' : 'block';
        expect(action, cellKey(from, to)).toBe(MATRIX[from][to]);
      }
  });
  it('has exactly the own policies of the table', () => {
    const own = policies
      .filter((p) => p.metadata.origin === 'USER_DEFINED')
      .map((p) => {
        const proto = p.ipProtocolScope.protocolFilter;
        const src = p.source.trafficFilter?.networkFilter?.networkIds.map((id) => networks.get(id)).join(', ');
        const dst = p.destination.trafficFilter?.ipAddressFilter?.items.map((i) => i.value).join(', ');
        return {
          name: p.name,
          action: p.action.type === 'ALLOW' ? 'Allow' : 'Block',
          protocol: proto?.protocol?.name ?? (proto?.preset?.name === 'TCP_UDP' ? 'TCP/UDP' : 'Any'),
          srcZone: zones.get(p.source.zoneId),
          src: src ?? 'Any',
          dstZone: zones.get(p.destination.zoneId),
          dst: dst ?? 'Any',
          dstPort: p.destination.trafficFilter?.portFilter?.items.map((i) => i.value).join(', ') ?? 'Any',
        };
      });
    expect(own).toEqual(POLICIES);
  });
});

describe('the validate view', () => {
  it('marks the line of the problem validate reports, and every other expect line of zone IoT as ok', async () => {
    const { PROBLEM, REVIEWED_LINE, validateLines } = await import('./views.ts');
    expect(PROBLEM.line).toBe(REVIEWED_LINE);
    expect(PROBLEM.message).toContain('"NAS"');
    expect(validateLines.filter((l) => l.mark === 'fail').map((l) => l.n)).toEqual([PROBLEM.line]);
    expect(validateLines.find((l) => l.mark === 'fail')!.text).toContain('to: NAS,');
    expect(validateLines[0]!.text.trim()).toBe('# from zone IoT');
    expect(validateLines.map((l) => l.text).join('\n')).not.toContain('from: zone:Hotspot');
    expect(validateLines.at(-1)!.text).toContain('to: internet');
    expect(validateLines.filter((l) => l.mark === 'ok').length).toBe(
      desired.expect.filter((e) => e.from[0] === 'zone:IoT').length,
    );
  });
});
