import { describe, expect, it } from 'vitest';
import type { Desired } from './desired.ts';
import { cellOfLine, linesOfCell, runPerCell, testsPerCell, zoneOfName, zoning } from './matrix.ts';

const d: Desired = {
  ports: [],
  networks: [
    { name: 'Home', vlan: 10, zone: 'Internal', line: 1 },
    { name: 'Media', vlan: 31, zone: 'IoT', line: 2 },
  ],
  devices: [{ name: 'nas', addresses: ['10.0.10.20'], line: 3 }],
  expect: [
    { from: ['zone:IoT'], to: ['zone:Internal'], ports: [], allow: false, line: 5 },
    { from: ['Media'], to: ['nas'], ports: ['tcp/32400'], allow: true, line: 6 },
    { from: ['zone:IoT'], to: ['gateway'], ports: [], allow: false, line: 7 },
    { from: ['zone:IoT'], to: ['internet'], ports: [], allow: true, line: 8 },
  ],
};
const z = zoning(d, (name) => (name === 'nas' ? 'Internal' : undefined), 'Gateway', 'External');

describe('zones of names', () => {
  it('maps zones, networks, devices, gateway and internet', () => {
    expect(['zone:IoT', 'Home', 'nas', 'gateway', 'internet', 'x'].map((n) => zoneOfName(n, z))).toEqual([
      'IoT',
      'Internal',
      'Internal',
      'Gateway',
      'External',
      undefined,
    ]);
  });
  it('finds the lines of a cell and the cell of a line', () => {
    expect(linesOfCell(d.expect, 'IoT', 'Internal', z).map((e) => e.line)).toEqual([5, 6]);
    expect(linesOfCell(d.expect, 'IoT', 'External', z).map((e) => e.line)).toEqual([8]);
    expect(cellOfLine(d.expect[2]!, z)).toBe('IoT → Gateway');
    expect(cellOfLine({ from: [], to: ['x'], ports: [], allow: true, line: 9 }, z)).toBe('? → ?');
  });
});

describe('tests and results per cell', () => {
  it('counts one test per port and pair', () => {
    const cells = testsPerCell(
      [
        { from: 'Media', to: 'Home', allow: false, line: 5, ports: ['tcp/22', 'tcp/80'] },
        { from: 'Media', to: 'nas', allow: true, line: 6, ports: ['tcp/32400'] },
        { from: 'Media', to: 'Home', allow: true, line: 9, ports: ['tcp/443'] },
        { from: 'ghost', to: 'ghost', allow: true, line: 9, ports: ['tcp/1'] },
      ],
      z,
    );
    expect(cells.get('IoT → Internal')).toEqual({
      tests: 4,
      pairs: [
        { from: 'Media', to: 'Home', tests: 3 },
        { from: 'Media', to: 'nas', tests: 1 },
      ],
    });
    expect(cells.get('? → ?')?.tests).toBe(1);
  });
  it('a cell fails with one failed test and is skipped only when nothing ran', () => {
    const cells = runPerCell(
      [
        { from: 'Media', to: 'Home', allow: false, status: 'ok', ports: ['tcp/22', 'tcp/80'] },
        { from: 'Media', to: 'Home', allow: false, status: 'FAIL', ports: ['tcp/443'], reason: 'r', line: 5 },
        { from: 'Media', to: 'internet', allow: true, status: 'skip', ports: ['tcp/22'], reason: 'r', line: 8 },
        { from: 'Media', to: 'gateway', allow: false, status: 'skip', ports: ['tcp/22'], reason: 'r', line: 7 },
        { from: 'Media', to: 'gateway', allow: false, status: 'ok', ports: ['tcp/80'] },
      ],
      z,
    );
    expect(cells.get('IoT → Internal')).toMatchObject({ ok: 2, fail: 1, skip: 0, status: 'FAIL' });
    expect(cells.get('IoT → Internal')?.failed).toHaveLength(1);
    expect(cells.get('IoT → External')).toMatchObject({ ok: 0, skip: 1, status: 'skip' });
    expect(cells.get('IoT → Gateway')).toMatchObject({ ok: 1, skip: 1, status: 'ok' });
  });
});
