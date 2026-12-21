import { describe, expect, it } from 'vitest';
import { check, inlineScripts, loaded, scriptsOf, staticImports } from './bundles.ts';

describe('scriptsOf', () => {
  it('finds script tags and module preloads', () => {
    const html = `<script type="module" src="/_astro/a.js"></script><link rel="modulepreload" href="/_astro/b.js">
      <script src="/_astro/a.js"></script>`;
    expect(scriptsOf(html)).toEqual(['/_astro/a.js', '/_astro/b.js']);
  });
});

describe('inlineScripts', () => {
  it('counts inline code, not external scripts or JSON-LD', () => {
    const html = `<script>a()</script><script src="/x.js"></script><script type="application/ld+json">{}</script>
      <script type="module">b()</script><script> </script>`;
    expect(inlineScripts(html)).toEqual(['a()', 'b()']);
  });
});

describe('staticImports', () => {
  it('finds static imports and re-exports, not dynamic ones', () => {
    const code = `import{a as b}from"./x.js";import "../y.js";export*from"./z.js";export{c}from"./w.js";import("./lazy.js")`;
    expect(staticImports(code)).toEqual(['./x.js', '../y.js', './z.js', './w.js']);
  });
});

describe('loaded and check', () => {
  const files: Record<string, string> = {
    '/_astro/page.js': 'import"./shared.js";import("./lazy.js")',
    '/_astro/shared.js': 'import"../_astro/page.js";' + 'x'.repeat(100),
    '/_astro/lazy.js': 'y'.repeat(10_000),
  };
  const read = (p: string) => files[p] ?? null;
  const html = '<script type="module" src="/_astro/page.js"></script><script>inline()</script>';

  it('follows static imports once', () => {
    expect(loaded(html, read)).toEqual(['/_astro/page.js', '/_astro/shared.js']);
  });
  it('passes within the budget', () => {
    expect(check('index.html', html, read, [{ name: 'small', pages: /./, budget: 1024 }])).toEqual([]);
  });
  it('fails above the budget and on missing files', () => {
    const problems = check('index.html', html + '<script src="/_astro/gone.js"></script>', read, [
      { name: 'tiny', pages: /index/, budget: 50 },
      { name: 'other pages', pages: /^404/, budget: 1 },
    ]);
    expect(problems).toEqual([
      'index.html: /_astro/gone.js is missing in dist',
      expect.stringMatching(/^index\.html: \d+ bytes of JavaScript while loading, 50 allowed \("tiny"\)$/),
    ]);
  });
});
