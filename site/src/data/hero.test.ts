// Guard: the picture at the top tells the truth about the example network, line by line of the run.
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
      const planned = plan.rows.filter((r) => r.from === lane.from && r.to === lane.to);
      const ran = run.rows.filter((r) => r.from === lane.from && r.to === lane.to);

      it('starts in the VLAN of its network', () => {
        expect(desired.networks.find((n) => n.name === lane.from)?.vlan).toBe(lane.vlan);
      });
      it('expects what the plan and the run say', () => {
        expect(planned.length).toBeGreaterThan(0);
        expect(ran.length).toBeGreaterThan(0);
        for (const r of [...planned, ...ran]) expect(r.allow).toBe(lane.expect === 'allow');
      });
      it('has exactly the outcome of the run', () => {
        const statuses = new Set(ran.map((r) => r.status));
        expect(statuses.has('skip')).toBe(false);
        if (verdict(lane) === 'ok') expect([...statuses]).toEqual(['ok']);
        else expect(statuses.has('FAIL')).toBe(true);
      });
      it('is described for screen readers', () => {
        expect(HERO_DESCRIPTION.toLowerCase()).toMatch(
          new RegExp(`${lane.from} \\(vlan ${lane.vlan}\\) to (the )?${lane.to}`.toLowerCase()),
        );
      });
    });
});
