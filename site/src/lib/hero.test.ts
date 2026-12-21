import { describe, expect, it } from 'vitest';
import { COMPACT, WIDE, bricks, drawLanes, head, jack, verdict, type Lane } from './hero.ts';

const lane = (expect: Lane['expect'], got: Lane['got']): Lane => ({
  from: 'A',
  to: 'B',
  vlan: 10,
  expect,
  got,
  target: 'house',
});
const LANES = [lane('block', 'stopped'), lane('block', 'through'), lane('allow', 'through')];

describe('verdict', () => {
  it('is ok when the firewall did what is expected', () => {
    expect(verdict(lane('block', 'stopped'))).toBe('ok');
    expect(verdict(lane('allow', 'through'))).toBe('ok');
  });
  it('is FAIL otherwise', () => {
    expect(verdict(lane('block', 'through'))).toBe('FAIL');
    expect(verdict(lane('allow', 'stopped'))).toBe('FAIL');
  });
});

describe('arrow heads and bricks', () => {
  it('draws an arrow head with its tip at the point', () => {
    expect(head(100, 50)).toBe('M92 44 L100 50 L92 56');
  });
  it('joints every course and every other vertical', () => {
    const d = bricks({ ...WIDE, wall: { x: 0, w: 20, y0: 0, y1: 60, brick: 20 } });
    expect(d).toBe('M0 20 H20 M0 40 H20 M10 0 V20 M10 40 V60');
  });
});

for (const [name, f] of [
  ['wide', WIDE],
  ['compact', COMPACT],
] as const)
  describe(`the ${name} frame`, () => {
    const lanes = drawLanes(f, LANES);
    it('starts every lane at the jack of the machine', () => {
      const j = jack(f);
      for (const l of lanes) expect(l.fan.startsWith(`M${Math.round(j.x * 10) / 10} `)).toBe(true);
      expect(j.x).toBeLessThan(f.trunkEnd);
    });
    it('keeps tag and chip on the line, clear of the gateway', () => {
      expect(f.column + f.tag.w + f.tag.gap + f.tag.chipW).toBeLessThan(f.gateway.x0);
      expect(f.wall.x).toBeGreaterThan(f.gateway.x0);
      expect(f.wall.x + f.wall.w).toBeLessThan(f.gateway.x1);
      expect(f.gateway.x1).toBeLessThan(f.result.x0);
      expect(f.result.x1).toBeLessThanOrEqual(f.width);
    });
    it('bounces a stopped connection and lets the others through', () => {
      expect(lanes[0]?.bounce).toBeDefined();
      expect(lanes[0]?.after).toBeUndefined();
      for (const l of lanes.slice(1)) {
        expect(l.after).toBeDefined();
        expect(l.bounce).toBeUndefined();
      }
    });
    it('reaches the wall within the way of its packet', () => {
      for (const l of lanes) {
        expect(l.cross).toBeGreaterThan(0.4);
        expect(l.cross).toBeLessThan(1);
      }
    });
    it('marks only the failed lane', () => {
      expect(lanes.map((l) => l.verdict)).toEqual(['ok', 'FAIL', 'ok']);
    });
  });
