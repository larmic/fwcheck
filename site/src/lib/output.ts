// Reads the console output of fwcheck plan and fwcheck run back into data, so the guide can show the real output
// and draw the same results into the zone matrix. The formats are the ones of internal/plan/write.go and
// internal/run/write.go; the example outputs are golden files that fwcheck itself writes (../site_example_test.go).

export type Source = { name: string; vlan: number; zone: string };
export type PlanRow = { from: string; to: string; allow: boolean; line: number; ports: string[] };
export type Plan = { file: string; tests: number; networks: number; sources: Source[]; rows: PlanRow[] };
export type Status = 'ok' | 'FAIL' | 'skip';
export type RunRow = {
  from: string;
  to: string;
  allow: boolean;
  status: Status;
  ports: string[];
  reason?: string;
  line?: number;
};
export type Run = {
  file: string;
  tests: number;
  passed: number;
  failed: number;
  skipped: number;
  sources: Source[];
  rows: RunRow[];
};

const SOURCE = /^from (.+) \(VLAN (\d+), zone (.+)\)$/;
const PLAN_ROW = /^ {2}→ (.+?) {2,}(allow|block) {2}line (\d+) +(.+)$/;
const RUN_ROW = /^ {2}(ok|FAIL|skip) +→ (.+?) {2,}(allow|block) {2}(.+)$/;
const RUN_REASON = /^(.+?): (.+) \(line (\d+)\)$/;
const ports = (s: string) => s.split(', ');

function sourceOf(line: string): Source | null {
  const m = SOURCE.exec(line);
  return m ? { name: m[1]!, vlan: Number(m[2]), zone: m[3]! } : null;
}

export function readPlan(text: string): Plan {
  const [head = '', ...lines] = text.split('\n');
  const m = /^(.+): (\d+) tests from (\d+) networks$/.exec(head);
  if (!m) throw new Error(`not the output of fwcheck plan: ${head}`);
  const plan: Plan = { file: m[1]!, tests: Number(m[2]), networks: Number(m[3]), sources: [], rows: [] };
  let from: Source | null = null;
  for (const line of lines) {
    const src = sourceOf(line);
    if (src) plan.sources.push((from = src));
    const row = PLAN_ROW.exec(line);
    if (row && from)
      plan.rows.push({
        from: from.name,
        to: row[1]!,
        allow: row[2] === 'allow',
        line: Number(row[3]),
        ports: ports(row[4]!),
      });
    if (line !== '' && !src && !row) from = null; // a section after the tests, e.g. "Not covered, no line applies:"
  }
  return plan;
}

export function readRun(text: string): Run {
  const [head = '', ...lines] = text.split('\n');
  const m = /^(.+): (\d+) tests: (\d+) passed, (\d+) failed, (\d+) skipped$/.exec(head);
  if (!m) throw new Error(`not the output of fwcheck run: ${head}`);
  const run: Run = {
    file: m[1]!,
    tests: Number(m[2]),
    passed: Number(m[3]),
    failed: Number(m[4]),
    skipped: Number(m[5]),
    sources: [],
    rows: [],
  };
  let from: Source | null = null;
  for (const line of lines) {
    const src = sourceOf(line);
    if (src) run.sources.push((from = src));
    const row = RUN_ROW.exec(line);
    if (!row || !from) continue;
    const reason = RUN_REASON.exec(row[4]!);
    run.rows.push({
      from: from.name,
      to: row[2]!,
      allow: row[3] === 'allow',
      status: row[1] as Status,
      ports: ports(reason ? reason[1]! : row[4]!),
      ...(reason ? { reason: reason[2]!, line: Number(reason[3]) } : {}),
    });
  }
  return run;
}
