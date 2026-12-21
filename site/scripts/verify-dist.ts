// Gate after the build (part of npm run verify): no page and no stylesheet loads anything from another host
// without a click (fonts are bundled, no CDN, no analytics), and every link to an anchor of the page has its target. Logic and tests: scripts/dist.ts, scripts/dist.test.ts
import { readFileSync, readdirSync } from 'node:fs';
import { join, relative } from 'node:path';
import { externalInCss, externalResources, missingFragments } from './dist.ts';

const DIST = 'dist';
const filesIn = (dir: string, ext: string): string[] =>
  readdirSync(dir, { withFileTypes: true }).flatMap((e) =>
    e.isDirectory() ? filesIn(join(dir, e.name), ext) : e.name.endsWith(ext) ? [join(dir, e.name)] : [],
  );

const pages = filesIn(DIST, '.html');
const styles = filesIn(DIST, '.css');
const problems = [
  ...pages.flatMap((f) => externalResources(readFileSync(f, 'utf8')).map((r) => `${relative(DIST, f)}: ${r}`)),
  ...pages.flatMap((f) =>
    missingFragments(readFileSync(f, 'utf8'), relative(DIST, f) === 'index.html').map(
      (href) => `${relative(DIST, f)}: link ${href} has no target`,
    ),
  ),
  ...styles.flatMap((f) => externalInCss(readFileSync(f, 'utf8')).map((r) => `${relative(DIST, f)}: ${r}`)),
];
if (pages.length === 0) problems.push('no pages in dist/: run npm run build first');
if (problems.length) {
  console.error(`Dist gate: ${problems.length} problem(s)\n` + problems.map((p) => `  ✖ ${p}`).join('\n'));
  process.exit(1);
}
console.log(
  `✓ Dist gate: ${pages.length} pages and ${styles.length} stylesheets load nothing from other hosts, every anchor link has its target`,
);
