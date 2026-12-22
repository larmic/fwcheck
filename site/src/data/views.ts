// The example files and outputs as lines for CodeFile: with the matrix cell every YAML line comes from, and with
// the marks of the review, the validation error and the failed test. Pure data, built from example.ts.
import { cellOfLine, type Zoning } from '../lib/matrix.ts';
import type { Desired } from '../lib/desired.ts';
import { TEXT, ZONING, desired, draft, review, run } from './example.ts';

export type Line = {
  n?: number;
  text: string;
  mark?: 'add' | 'del' | 'hot' | 'fail' | 'ok';
  note?: string;
  cell?: string;
};

const numbered = (text: string): Line[] =>
  text
    .trimEnd()
    .split('\n')
    .map((t, i) => ({ n: i + 1, text: t }));

/** The id of a cell of the zone matrix in draft mode (ZoneMatrix.astro) */
export const draftCellId = (cell: string) => `draft-${cell.replace(' → ', '-')}`.toLowerCase();

/** A desired state with the cell of the matrix at every line under expect */
function withCells(text: string, d: Desired, z: Zoning): Line[] {
  const cells = new Map(d.expect.map((e) => [e.line, cellOfLine(e, z)]));
  return numbered(text).map((l) => {
    const cell = cells.get(l.n!);
    return cell ? { ...l, note: cell, cell: draftCellId(cell) } : l;
  });
}

export const draftLines = withCells(TEXT.draft, draft, ZONING);

/** Lines first to last (1-based, inclusive) */
export const excerpt = (lines: Line[], first: number, last: number) =>
  lines.filter((l) => l.n !== undefined && l.n >= first && l.n <= last);

/** The line of the exception the review gives a why */
const reviewed = desired.expect.find((e) => e.why !== undefined && e.to.includes('nas'))!;
export const REVIEWED_LINE = reviewed.line;

/** The draft around that line */
export const reviewBefore = excerpt(numbered(TEXT.draft), REVIEWED_LINE - 2, REVIEWED_LINE + 2);

/** The diff of the review around that line */
export const reviewAfter: Line[] = review
  .filter((l) => l.line >= REVIEWED_LINE - 2 && l.line <= REVIEWED_LINE + 3)
  .map((l) => ({ n: l.line, text: l.text, ...(l.op !== 'same' ? { mark: l.op } : {}) }));

/** The reviewed file with a typo, as in TestSiteExample ("to: nas," → "to: NAS,") */
export const typoLines: Line[] = excerpt(numbered(TEXT.desired), REVIEWED_LINE - 1, REVIEWED_LINE + 1).map((l) =>
  l.n === REVIEWED_LINE ? { ...l, text: l.text.replace('to: nas,', 'to: NAS,'), mark: 'fail' } : l,
);

/** The problem fwcheck validate reports for the typo: `fwcheck.yaml:<line>: <message>` */
const problem = /^fwcheck\.yaml:(\d+): (.*)$/m.exec(TEXT.validateError);
if (!problem) throw new Error('validate-error.txt has no fwcheck.yaml:<line>: problem');
export const PROBLEM = { line: Number(problem[1]), message: problem[2]! };

/** The lines of zone IoT in the file with the typo, each with the result of validate: ok, or the problem */
export const validateLines: Line[] = (() => {
  const iot = desired.expect.filter((e) => e.from.some((f) => f === 'zone:IoT' || ZONING.zoneOf(f) === 'IoT'));
  const starts = new Set(iot.map((e) => e.line));
  const lines = numbered(TEXT.desired);
  const first = iot[0]!.line;
  // the group: its comment line, then every line up to the blank line that ends it
  const end = lines.findIndex((l) => l.n! > first && l.text.trim() === '');
  return excerpt(lines, first - 1, end < 0 ? lines.length : end).map((l): Line => {
    if (l.n === PROBLEM.line)
      return { ...l, text: l.text.replace('to: nas,', 'to: NAS,'), mark: 'fail', note: 'problem' };
    return starts.has(l.n!) ? { ...l, mark: 'ok', note: 'ok' } : l;
  });
})();

/** The expect lines of zone IoT in the reviewed file */
export const iotLines = excerpt(
  withCells(TEXT.desired, desired, ZONING),
  REVIEWED_LINE - 2,
  desired.expect.filter((e) => e.from[0] === 'zone:IoT').at(-1)!.line,
);

const output = (text: string, fail?: RegExp): Line[] =>
  text
    .trimEnd()
    .split('\n')
    .map((t) => (fail?.test(t) ? { text: t, mark: 'fail' } : { text: t }));

export const validateOk = output(TEXT.validate);
export const validateError = output(TEXT.validateError, /^fwcheck\.yaml:\d+:/);
export const planOutput = output(TEXT.plan);
export const runOutput = output(TEXT.run, /^ {2}FAIL/);
export const netnsOutput = output(TEXT.netns);
export const installNetnsLines = numbered(TEXT.installNetns);

/** The block of the run output for the source with the failed test, with the summary line on top */
export function runExcerpt(): Line[] {
  const failed = run.rows.find((r) => r.status === 'FAIL')!;
  const lines = output(TEXT.run, /^ {2}FAIL/);
  const start = lines.findIndex((l) => l.text.startsWith(`from ${failed.from} (`));
  let end = lines.findIndex((l, i) => i > start && l.text === '');
  if (end < 0) end = lines.length;
  return [lines[0]!, { text: '' }, ...lines.slice(start, end)];
}
