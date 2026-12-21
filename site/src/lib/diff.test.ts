import { describe, expect, it } from 'vitest';
import { diffLines } from './diff.ts';

describe('diffLines', () => {
  it('marks changed, added and removed lines', () => {
    expect(diffLines('a\nb\nc\nd', 'a\nB\nc\nd\ne')).toEqual([
      { op: 'same', text: 'a', line: 1 },
      { op: 'del', text: 'b', line: 2 },
      { op: 'add', text: 'B', line: 2 },
      { op: 'same', text: 'c', line: 3 },
      { op: 'same', text: 'd', line: 4 },
      { op: 'add', text: 'e', line: 5 },
    ]);
  });
  it('handles removals at the end and identical texts', () => {
    expect(diffLines('a\nb', 'a')).toEqual([
      { op: 'same', text: 'a', line: 1 },
      { op: 'del', text: 'b', line: 2 },
    ]);
    expect(diffLines('x', 'x')).toEqual([{ op: 'same', text: 'x', line: 1 }]);
  });
});
