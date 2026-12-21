import { describe, expect, it } from 'vitest';
import { readDesired } from './desired.ts';

const FILE = `version: 1
ports: [tcp/22]
networks:
  Home: { vlan: 10, zone: Internal }
  IoT:  { vlan: 30, zone: IoT }
devices:
  nas: 10.0.10.20
  speakers: [10.0.30.21, 10.0.30.22]
expect:
  - { from: zone:Internal, to: zone:IoT, allow: true }
  # a comment
  - { from: [IoT], to: nas, ports: [tcp/445], allow: false,
      why: backups only }
`;

describe('readDesired', () => {
  it('reads networks, devices and lines with their line numbers', () => {
    expect(readDesired(FILE)).toEqual({
      ports: ['tcp/22'],
      networks: [
        { name: 'Home', vlan: 10, zone: 'Internal', line: 4 },
        { name: 'IoT', vlan: 30, zone: 'IoT', line: 5 },
      ],
      devices: [
        { name: 'nas', addresses: ['10.0.10.20'], line: 7 },
        { name: 'speakers', addresses: ['10.0.30.21', '10.0.30.22'], line: 8 },
      ],
      expect: [
        { from: ['zone:Internal'], to: ['zone:IoT'], ports: [], allow: true, line: 10 },
        { from: ['IoT'], to: ['nas'], ports: ['tcp/445'], allow: false, why: 'backups only', line: 12 },
      ],
    });
  });
  it('accepts a single default port and a file without devices', () => {
    const d = readDesired('version: 1\nports: tcp/22\nexpect: []\n');
    expect(d).toEqual({ ports: ['tcp/22'], networks: [], devices: [], expect: [] });
    expect(readDesired('version: 1\n').ports).toEqual([]);
  });
  it('rejects what is no desired state', () => {
    expect(() => readDesired('- a\n- b\n')).toThrow('a desired state is a mapping');
    expect(() => readDesired('a: [\n')).toThrow('invalid YAML');
  });
});
