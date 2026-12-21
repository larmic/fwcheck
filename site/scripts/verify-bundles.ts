// Gate after the build (part of npm run verify): every page stays light. The content is plain HTML and readable
// without JavaScript; scripts only add comfort (open a step from a link, highlight a matrix cell's lines).
// Logic and tests: scripts/bundles.ts, scripts/bundles.test.ts
import { readFileSync, readdirSync } from 'node:fs';
import { join, relative } from 'node:path';
import { check, type Rule } from './bundles.ts';

const DIST = 'dist';

export const RULES: Rule[] = [{ name: 'light pages', pages: /./, budget: 32 * 1024 }];

const pagesIn = (dir: string): string[] =>
  readdirSync(dir, { withFileTypes: true }).flatMap((e) =>
    e.isDirectory() ? pagesIn(join(dir, e.name)) : e.name.endsWith('.html') ? [join(dir, e.name)] : [],
  );

const read = (path: string) => {
  try {
    return readFileSync(join(DIST, path), 'utf8');
  } catch {
    return null;
  }
};

const pages = pagesIn(DIST);
const problems = pages.flatMap((file) => check(relative(DIST, file), readFileSync(file, 'utf8'), read, RULES));
if (pages.length === 0) problems.push('no pages in dist/: run npm run build first');
if (problems.length) {
  console.error(`Bundle gate: ${problems.length} problem(s)\n` + problems.map((p) => `  ✖ ${p}`).join('\n'));
  process.exit(1);
}
console.log(`✓ Bundle gate: ${pages.length} pages within ${RULES[0]!.budget / 1024} KB of JavaScript`);
