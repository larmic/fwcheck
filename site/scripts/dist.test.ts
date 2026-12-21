import { describe, expect, it } from 'vitest';
import { externalInCss, externalResources, isForeign, missingFragments } from './dist.ts';

describe('isForeign', () => {
  it.each([
    ['/_astro/x.css', false],
    ['#step-run', false],
    ['https://fwcheck.larmic.de/x.svg', false],
    ['https://larmic.de/impressum/', true],
    ['//cdn.example.org/x.js', true],
    ['http://example.org', true],
    ['https://exa mple.org:99999/', true],
  ])('%s → %s', (url, foreign) => expect(isForeign(url)).toBe(foreign));
});

describe('externalResources', () => {
  it('ignores links and own resources', () => {
    const html = `<a href="https://github.com/larmic/fwcheck">repo</a><link rel="canonical" href="https://x.org/">
      <link rel="stylesheet" href="/_astro/a.css"><script src="/_astro/a.js"></script><img src="/a.svg" alt="">`;
    expect(externalResources(html)).toEqual([]);
  });
  it('finds everything that loads from elsewhere', () => {
    const html = `<link rel="stylesheet" href="https://fonts.example.org/a.css"><script src="https://cdn.example.org/a.js"></script>
      <img srcset="/a.png 1x, https://img.example.org/b.png 2x" alt=""><video poster='https://v.example.org/p.png'></video>
      <div style="background: url(https://bg.example.org/x.png)"></div><object data=https://o.example.org/x></object>
      <style>@import "https://css.example.org/x.css"; .a { background: url('/own.png') }</style>`;
    expect(externalResources(html)).toEqual([
      '<link rel="stylesheet"> https://fonts.example.org/a.css',
      '<script src> https://cdn.example.org/a.js',
      '<img srcset> https://img.example.org/b.png',
      '<video poster> https://v.example.org/p.png',
      'style url() https://bg.example.org/x.png',
      '<object data> https://o.example.org/x',
      '<style> https://css.example.org/x.css',
    ]);
  });
  it('finds foreign urls in stylesheets', () => {
    expect(externalInCss(`@font-face{src:url(/_astro/n.woff2)}a{background:url("https://x.org/y.png")}`)).toEqual([
      'url() https://x.org/y.png',
    ]);
  });
});

describe('missingFragments', () => {
  const html = `<h2 id="why">Why</h2><span id="draft-L28"></span><a href="#why">a</a><a class="x" href="#draft-L28">b</a>
    <a href="#gone">c</a><a href="/#setup">d</a><a href="/other/">e</a><a href="https://x.org/#y">f</a><a href="#gone">g</a>`;
  it('finds links to ids that do not exist, once each', () => {
    expect(missingFragments(html, true)).toEqual(['#gone', '/#setup']);
  });
  it('checks /#x links only on the start page', () => {
    expect(missingFragments(html, false)).toEqual(['#gone']);
  });
});
