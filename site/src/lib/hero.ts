// The picture at the top of the guide: a Linux machine sends test connections, one per VLAN, through the firewall of
// the UniFi gateway; each lane says what was expected, the result column what happened. This module only computes
// the drawing (positions and SVG paths) for two frames: a wide one, and a compact one for phones whose text stays
// readable when the picture is about 340 px wide. HeroPicture.astro renders it; src/data/hero.ts holds the lanes.

/** What the desired state says about a connection, and what the firewall did with it */
export type Expect = 'block' | 'allow';
export type Got = 'stopped' | 'through';
export type Target = 'guest' | 'house' | 'nas';

export interface Lane {
  from: string;
  to: string;
  vlan: number; // the VLAN of the source network
  expect: Expect;
  got: Got;
  target: Target; // the little drawing in the result column
}

/** ok when the firewall did what the desired state expects, FAIL otherwise (like a line of fwcheck run) */
export const verdict = (lane: Lane): 'ok' | 'FAIL' =>
  (lane.expect === 'block') === (lane.got === 'stopped') ? 'ok' : 'FAIL';

/** Where everything sits, in the units of the viewBox */
export interface Frame {
  width: number;
  height: number;
  label: { x: number; y: number; y2: number; anchor: 'start' | 'middle' }; // "Linux machine", "e.g. a Raspberry Pi"
  board: { x: number; y: number; size: number }; // the drawing of the machine (64 x 64 units)
  trunkEnd: number; // x where the trunk cable fans out into the lanes
  column: number; // x of the lane name, the VLAN tag and the chip
  lanes: readonly [number, number, number]; // y of each lane
  tag: { w: number; h: number; gap: number; chipW: number }; // VLAN tag, then the "should …" chip on the same line
  name: number; // distance of the lane name above its line
  gateway: { x0: number; x1: number; y0: number; y1: number; icon: number };
  wall: { x: number; w: number; y0: number; y1: number; brick: number };
  result: { x0: number; x1: number; y0: number; y1: number };
  targets: boolean; // draw the target drawings in the result column
}

export const WIDE: Frame = {
  width: 480,
  height: 258,
  label: { x: 0, y: 156, y2: 173, anchor: 'start' },
  board: { x: 0, y: 76, size: 70 },
  trunkEnd: 100,
  column: 128,
  lanes: [58, 120, 182],
  tag: { w: 54, h: 18, gap: 6, chipW: 86 },
  name: 15,
  gateway: { x0: 284, x1: 340, y0: 40, y1: 226, icon: 52 },
  wall: { x: 298, w: 28, y0: 50, y1: 216, brick: 18 },
  result: { x0: 368, x1: 478, y0: 30, y1: 214 },
  targets: true,
};

export const COMPACT: Frame = {
  width: 400,
  height: 266,
  label: { x: 0, y: 15, y2: 33, anchor: 'start' },
  board: { x: 0, y: 56, size: 50 },
  trunkEnd: 62,
  column: 80,
  lanes: [76, 140, 204],
  tag: { w: 72, h: 24, gap: 6, chipW: 108 },
  name: 18,
  gateway: { x0: 274, x1: 320, y0: 50, y1: 232, icon: 44 },
  wall: { x: 283, w: 28, y0: 60, y1: 222, brick: 18 },
  result: { x0: 330, x1: 398, y0: 50, y1: 232 },
  targets: false,
};

/** The right edge of the network jack of the board drawing, and the start of the trunk cable */
export function jack(f: Frame): { x: number; y: number } {
  const k = f.board.size / 64;
  return { x: f.board.x + 54.8 * k, y: f.board.y + 33.7 * k };
}

const r1 = (n: number) => Math.round(n * 10) / 10;

/** The bricks of the wall: horizontal joints every brick, vertical joints in every other course */
export function bricks(f: Frame): string {
  const { x, w, y0, y1, brick } = f.wall;
  const parts: string[] = [];
  for (let y = y0 + brick; y < y1 - 2; y += brick) parts.push(`M${x} ${y} H${x + w}`);
  for (let y = y0, k = 0; y < y1 - 2; y += brick, k++) if (k % 2 === 0) parts.push(`M${x + w / 2} ${y} V${y + brick}`);
  return parts.join(' ');
}

/** An arrow head pointing right, its tip at (x, y) */
export const head = (x: number, y: number): string => `M${x - 8} ${y - 6} L${x} ${y} L${x - 8} ${y + 6}`;

export interface LaneDrawing {
  lane: Lane;
  y: number;
  verdict: 'ok' | 'FAIL';
  fan: string; // from the jack along the trunk, into the lane, up to the wall
  after?: string; // behind the wall, to the result column (when the connection got through)
  bounce?: string; // the arc back from the wall (when it was stopped)
  bounceHead?: string;
  head: string;
  packet: string; // the whole way a packet travels, for the animation
  cross: number; // share of the packet's way at which it reaches the wall (0..1)
}

function bezierLength(p0: number[], p1: number[], p2: number[], p3: number[]): number {
  let len = 0;
  let prev = p0;
  for (let i = 1; i <= 40; i++) {
    const t = i / 40;
    const a = (1 - t) ** 3;
    const b = 3 * (1 - t) ** 2 * t;
    const c = 3 * (1 - t) * t ** 2;
    const d = t ** 3;
    const p = [0, 1].map((j) => a * p0[j]! + b * p1[j]! + c * p2[j]! + d * p3[j]!);
    len += Math.hypot(p[0]! - prev[0]!, p[1]! - prev[1]!);
    prev = p;
  }
  return len;
}

/** Everything needed to draw the lanes of a frame */
export function drawLanes(f: Frame, lanes: readonly Lane[]): LaneDrawing[] {
  const j = jack(f);
  const tx = f.trunkEnd;
  const cx = f.column;
  const wx = f.wall.x;
  return lanes.map((lane, i) => {
    const y = f.lanes[i]!;
    const sy = r1(j.y + (i - 1) * 4); // the three wires of the trunk, 4 units apart
    const fanCurve = `C${tx + 12} ${sy} ${cx - 12} ${y} ${cx} ${y}`;
    const start = `M${r1(j.x)} ${sy} L${tx} ${sy} ${fanCurve}`;
    const toWall = bezierLength([tx, sy], [tx + 12, sy], [cx - 12, y], [cx, y]) + (tx - j.x) + (wx - cx);
    const base = { lane, y, verdict: verdict(lane), fan: `${start} L${wx - 4} ${y}` };
    if (lane.got === 'stopped') {
      // the arc back starts above the tag and the chip, so it never touches them
      const lift = f.tag.h / 2 + 2;
      const arc = `C${wx - 10} ${y - lift - 16} ${wx - 40} ${y - lift - 20} ${wx - 52} ${y - lift - 8}`;
      const arcLength = bezierLength(
        [wx - 6, y - lift],
        [wx - 10, y - lift - 16],
        [wx - 40, y - lift - 20],
        [wx - 52, y - lift - 8],
      );
      const ty = y - lift - 8; // where the arc ends, its arrow head pointing down-left
      return {
        ...base,
        head: head(wx - 5, y),
        bounce: `M${wx - 6} ${y - lift} ${arc}`,
        bounceHead: `M${wx - 59} ${ty - 5} L${wx - 52} ${ty + 1} L${wx - 45} ${ty - 3}`,
        packet: `${start} L${wx - 6} ${y} L${wx - 6} ${y - lift} ${arc}`,
        cross: toWall / (toWall + lift + arcLength),
      };
    }
    const end = f.result.x0 - 6;
    return {
      ...base,
      after: `M${wx - 4} ${y} L${end} ${y}`,
      head: head(end, y),
      packet: `${start} L${end - 4} ${y}`,
      cross: (toWall + f.wall.w / 2) / (toWall + (end - 4 - wx)),
    };
  });
}
