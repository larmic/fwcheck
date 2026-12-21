// A line diff (longest common subsequence), enough to show what a review changed in a draft.

export type DiffLine = { op: 'same' | 'del' | 'add'; text: string; line: number };

/** The lines of b compared with a; `line` is the line in b (for del: in a). */
export function diffLines(a: string, b: string): DiffLine[] {
  const x = a.split('\n');
  const y = b.split('\n');
  const lcs: number[][] = Array.from({ length: x.length + 1 }, () => new Array<number>(y.length + 1).fill(0));
  for (let i = x.length - 1; i >= 0; i--)
    for (let j = y.length - 1; j >= 0; j--)
      lcs[i]![j] = x[i] === y[j] ? lcs[i + 1]![j + 1]! + 1 : Math.max(lcs[i + 1]![j]!, lcs[i]![j + 1]!);
  const out: DiffLine[] = [];
  let i = 0;
  let j = 0;
  while (i < x.length || j < y.length) {
    if (i < x.length && j < y.length && x[i] === y[j]) {
      i++;
      out.push({ op: 'same', text: y[j++]!, line: j });
    } else if (j < y.length && (i >= x.length || lcs[i]![j + 1]! > lcs[i + 1]![j]!))
      out.push({ op: 'add', text: y[j]!, line: ++j });
    else out.push({ op: 'del', text: x[i]!, line: ++i });
  }
  return out;
}
