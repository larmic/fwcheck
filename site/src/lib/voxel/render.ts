// Voxel renderer, taken from larmic.de (src/lib/voxel): turns pixel grids (see textures.ts) into static SVG.
// Runs at build time only; the result goes into the pages with set:html or is served as the favicon.
import type { Grid, Palette } from './textures';

import { FACE_LEFT, FACE_RIGHT, FACE_TOP, type Matrix } from './cube';

function f(v: number): string {
  const r = Math.round(v * 1000) / 1000;
  if (Math.abs(r) < 1e-9) return '0';
  return r.toFixed(3).replace(/\.?0+$/, '');
}

function attr(fill: string, op = 1): string {
  return ` fill="${fill}"` + (op !== 1 ? ` opacity="${f(op)}"` : '');
}

function rect(x: number, y: number, w: number, h: number, extra = ''): string {
  return `<rect${x ? ` x="${f(x)}"` : ''}${y ? ` y="${f(y)}"` : ''} width="${f(w)}" height="${f(h)}"${extra}/>`;
}

type Box = [x: number, y: number, w: number, h: number];
const widthOf = (grid: Grid) => grid[0]?.length ?? 0;
/** Key of a colour layer: layer|fill|opacity */
function parseKey(key: string): [layer: number, fill: string, op: number] {
  const [layer = '0', fill = '', op = '1'] = key.split('|');
  return [Number(layer), fill, Number(op)];
}

// Merge the cells of one colour into as few rectangles as possible
function cellsToRects(cells: Set<string>): Box[] {
  const rows = new Map<number, number[]>();
  for (const c of cells) {
    const [x = 0, y = 0] = c.split(',').map(Number);
    if (!rows.has(y)) rows.set(y, []);
    rows.get(y)!.push(x);
  }
  const runs: [x: number, y: number, w: number][] = [];
  for (const [y, xs] of rows) {
    xs.sort((a, b) => a - b);
    const [first = 0, ...rest] = xs;
    let start = first;
    let prev = first;
    for (const x of [...rest, NaN]) {
      if (x === prev + 1) {
        prev = x;
        continue;
      }
      runs.push([start, y, prev - start + 1]);
      start = prev = x;
    }
  }
  runs.sort((a, b) => a[0] - b[0] || a[2] - b[2] || a[1] - b[1]);
  const out: Box[] = [];
  for (const [x, y, w] of runs) {
    const last = out.at(-1);
    if (last && last[0] === x && last[2] === w && last[1] + last[3] === y) last[3] += 1;
    else out.push([x, y, w, 1]);
  }
  return out;
}

export function gridSvg(grid: Grid, pal: Palette): string {
  const H = grid.length;
  const W = widthOf(grid);
  const cells = new Map<string, Set<string>>();
  let full = true;
  grid.forEach((row, y) => {
    if (row.length !== W) throw new Error(`grid row has the wrong length: ${row}`);
    [...row].forEach((ch, x) => {
      const layers = pal[ch];
      if (!layers) {
        full = false;
        return;
      }
      layers.forEach(([fill, op], li) => {
        const key = `${li}|${fill}|${op}`;
        if (!cells.has(key)) cells.set(key, new Set());
        cells.get(key)!.add(`${x},${y}`);
      });
    });
  });
  const out: string[] = [];
  // If the grid covers everything, the most frequent colour of the lowest layer becomes one rectangle under it all
  const baseKey = full
    ? [...cells.keys()].filter((k) => k.startsWith('0|')).sort((a, b) => cells.get(b)!.size - cells.get(a)!.size)[0]
    : undefined;
  if (baseKey) {
    const [, fill, op] = parseKey(baseKey);
    out.push(rect(0, 0, W, H, attr(fill, op)));
  }
  const keys = [...cells.keys()].sort(
    (a, b) => parseKey(a)[0] - parseKey(b)[0] || cells.get(b)!.size - cells.get(a)!.size || a.localeCompare(b),
  );
  for (const key of keys) {
    if (key === baseKey) continue;
    const [, fill, op] = parseKey(key);
    const rs = cellsToRects(cells.get(key)!);
    const [only] = rs;
    if (only && rs.length === 1) out.push(rect(...only, attr(fill, op)));
    else out.push(`<g${attr(fill, op)}>` + rs.map((r) => rect(...r)).join('') + '</g>');
  }
  return out.join('');
}

function face(m: Matrix, grid: Grid, pal: Palette, shade: [string, number]): string {
  const W = widthOf(grid);
  const H = grid.length;
  const s = `<g transform="matrix(${m.map(f).join(',')})">` + gridSvg(grid, pal);
  return s + rect(0, 0, W, H, attr(shade[0], shade[1])) + '</g>';
}

/** The three visible faces of a cube (8×8 textures), shaded: top lighter, left slightly and right more darkened */
export function cubeFaces(T: Grid, L: Grid, R: Grid, pal: Palette): string {
  return (
    face(FACE_TOP, T, pal, ['#ffffff', 0.05]) +
    face(FACE_LEFT, L, pal, ['#000', 0.08]) +
    face(FACE_RIGHT, R, pal, ['#000', 0.26])
  );
}
