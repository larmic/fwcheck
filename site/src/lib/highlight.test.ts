import { describe, expect, it } from 'vitest';
import { outputTokens, yamlTokens } from './highlight.ts';

describe('yamlTokens', () => {
  it('colours keys, booleans, special names and the comment', () => {
    expect(yamlTokens('  - { from: zone:IoT, to: gateway, allow: true }  # policy "IoT DNS"')).toEqual([
      { kind: 'text', text: '  - { ' },
      { kind: 'key', text: 'from' },
      { kind: 'text', text: ': ' },
      { kind: 'name', text: 'zone:IoT' },
      { kind: 'text', text: ', ' },
      { kind: 'key', text: 'to' },
      { kind: 'text', text: ': ' },
      { kind: 'name', text: 'gateway' },
      { kind: 'text', text: ', ' },
      { kind: 'key', text: 'allow' },
      { kind: 'text', text: ': ' },
      { kind: 'bool', text: 'true' },
      { kind: 'text', text: ' }  ' },
      { kind: 'comment', text: '# policy "IoT DNS"' },
    ]);
  });
  it('reads keys with spaces, as network names have them', () => {
    expect(yamlTokens('  Smart Home: { vlan: 30 }').slice(0, 3)).toEqual([
      { kind: 'text', text: '  ' },
      { kind: 'key', text: 'Smart Home' },
      { kind: 'text', text: ': { ' },
    ]);
  });
  it('keeps # inside quotes and whole comment lines', () => {
    expect(yamlTokens('why: "a #1 reason"')).toEqual([
      { kind: 'key', text: 'why' },
      { kind: 'text', text: ': "a #1 reason"' },
    ]);
    expect(yamlTokens('# only a comment')).toEqual([{ kind: 'comment', text: '# only a comment' }]);
    expect(yamlTokens('')).toEqual([]);
  });
});

describe('outputTokens', () => {
  it('marks statuses and reasons', () => {
    expect(outputTokens('  FAIL  → Home  block  tcp/443: expected block, got connected (line 45)')).toEqual([
      { kind: 'text', text: '  ' },
      { kind: 'fail', text: 'FAIL' },
      { kind: 'text', text: '  → Home  block  tcp/443' },
      { kind: 'fail', text: ': expected block, got connected (line 45)' },
    ]);
    expect(outputTokens('  skip  → internet  allow  tcp/22: no target (line 4)').map((t) => t.kind)).toEqual([
      'text',
      'skip',
      'text',
      'muted',
    ]);
    expect(outputTokens('  ok    → Home  block  tcp/22').map((t) => t.kind)).toEqual(['text', 'ok', 'text']);
  });
  it('leaves other lines alone', () => {
    expect(outputTokens('from Home (VLAN 10, zone Internal)')).toEqual([
      { kind: 'text', text: 'from Home (VLAN 10, zone Internal)' },
    ]);
  });
});
