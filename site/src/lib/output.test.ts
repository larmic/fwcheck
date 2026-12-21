import { describe, expect, it } from 'vitest';
import { readPlan, readRun } from './output.ts';

const PLAN = `fwcheck.yaml: 6 tests from 2 networks

from Home (VLAN 10, zone Internal)
  → Smart Home  allow  line 17   tcp/22, tcp/random

from Smart Home (VLAN 30, zone IoT)
  → Home        block  line 19   tcp/22, tcp/80
  → gateway     allow  line 22   tcp/53, udp/53

Not covered, no line applies:
  Home → gateway
`;

const RUN = `fwcheck.yaml: 6 tests: 3 passed, 1 failed, 2 skipped

from Smart Home (VLAN 30, zone IoT)
  ok    → Home      block  tcp/22, tcp/41237
  FAIL  → Home      block  tcp/443: expected block, got connected (line 45)
  skip  → internet  allow  tcp/22, tcp/80: no internet target configured (FWCHECK_INTERNET_HOST) (line 50)
  ok    → nas       allow  tcp/32400
`;

describe('readPlan', () => {
  it('reads header, sources and rows, and stops at the sections after them', () => {
    expect(readPlan(PLAN)).toEqual({
      file: 'fwcheck.yaml',
      tests: 6,
      networks: 2,
      sources: [
        { name: 'Home', vlan: 10, zone: 'Internal' },
        { name: 'Smart Home', vlan: 30, zone: 'IoT' },
      ],
      rows: [
        { from: 'Home', to: 'Smart Home', allow: true, line: 17, ports: ['tcp/22', 'tcp/random'] },
        { from: 'Smart Home', to: 'Home', allow: false, line: 19, ports: ['tcp/22', 'tcp/80'] },
        { from: 'Smart Home', to: 'gateway', allow: true, line: 22, ports: ['tcp/53', 'udp/53'] },
      ],
    });
  });
  it('rejects other output', () => expect(() => readPlan('hello')).toThrow('not the output of fwcheck plan'));
});

describe('readRun', () => {
  it('reads counts, statuses, ports, reasons and lines', () => {
    const run = readRun(RUN);
    expect(run).toMatchObject({ file: 'fwcheck.yaml', tests: 6, passed: 3, failed: 1, skipped: 2 });
    expect(run.sources).toEqual([{ name: 'Smart Home', vlan: 30, zone: 'IoT' }]);
    expect(run.rows).toEqual([
      { from: 'Smart Home', to: 'Home', allow: false, status: 'ok', ports: ['tcp/22', 'tcp/41237'] },
      {
        from: 'Smart Home',
        to: 'Home',
        allow: false,
        status: 'FAIL',
        ports: ['tcp/443'],
        reason: 'expected block, got connected',
        line: 45,
      },
      {
        from: 'Smart Home',
        to: 'internet',
        allow: true,
        status: 'skip',
        ports: ['tcp/22', 'tcp/80'],
        reason: 'no internet target configured (FWCHECK_INTERNET_HOST)',
        line: 50,
      },
      { from: 'Smart Home', to: 'nas', allow: true, status: 'ok', ports: ['tcp/32400'] },
    ]);
  });
  it('rejects other output', () =>
    expect(() => readRun('fwcheck.yaml: 1 tests from 1 networks')).toThrow('fwcheck run'));
});
