// Guard: the picture at the top tells the truth about the example network.
import { describe, expect, it } from 'vitest';
import { verdict } from '../lib/hero.ts';
import { desired, plan, run } from './example.ts';
import { HERO_DESCRIPTION, HERO_LANES } from './hero.ts';

describe('the lanes of the hero picture', () => {
  it('are sorted by VLAN', () => {
    const vlans = HERO_LANES.map((l) => l.vlan);
    expect(vlans).toEqual([...vlans].sort((a, b) => a - b));
  });

  for (const lane of HERO_LANES)
    describe(`${lane.from} → ${lane.to}`, () => {
      it('starts in the VLAN of its network', () => {
        expect(desired.networks.find((n) => n.name === lane.from)?.vlan).toBe(lane.vlan);
      });
      it('expects what the plan says', () => {
        const rows = plan.rows.filter((r) => r.from === lane.from && r.to === lane.to);
        expect(rows.length).toBeGreaterThan(0);
        for (const r of rows) expect(r.allow).toBe(lane.expect === 'allow');
      });
      it('has the verdict of the run (the internet is skipped there)', () => {
        const rows = run.rows.filter((r) => r.from === lane.from && r.to === lane.to);
        const statuses = new Set(rows.map((r) => r.status));
        if (lane.to === 'internet') expect([...statuses]).toEqual(['skip']);
        else expect(statuses.has(verdict(lane))).toBe(true);
      });
      it('is described for screen readers', () => {
        expect(HERO_DESCRIPTION).toContain(
          `${lane.from} (VLAN ${lane.vlan}) to ${lane.to === 'internet' ? 'the internet' : lane.to}`,
        );
      });
    });
});
