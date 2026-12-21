// Checks of the built site (pure, without the file system, so they can be tested; verify-dist.ts reads the files).
// No external resources without a click: whatever the browser fetches on its own while loading (scripts, images,
// stylesheets, fonts, previews, iframes, url() in CSS) comes from the site itself. Links (<a href>) and hints like
// canonical are fine, only a click (or nobody) loads them.

const OWN_HOSTS = new Set(['fwcheck.larmic.de']);
/** <link rel="..."> values that load nothing */
const NON_LOADING_REL = new Set([
  'canonical',
  'alternate',
  'me',
  'author',
  'license',
  'sitemap',
  'help',
  'next',
  'prev',
]);

const attr = (attrs: string, name: string): string | null => {
  const m = attrs.match(new RegExp(`(?:^|\\s)${name}\\s*=\\s*(?:"([^"]*)"|'([^']*)'|([^\\s>]+))`, 'i'));
  return m ? (m[1] ?? m[2] ?? m[3] ?? '') : null;
};

/** Is the address foreign (http, https or protocol-relative to another host)? */
export function isForeign(url: string): boolean {
  const u = url.trim();
  if (!/^(https?:)?\/\//i.test(u)) return false;
  try {
    return !OWN_HOSTS.has(new URL(u, 'https://fwcheck.larmic.de').hostname);
  } catch {
    return true;
  }
}

/** Addresses in CSS: url(...) and @import */
const cssUrls = (css: string) => [...css.matchAll(/(?:url\(\s*['"]?|@import\s+['"])([^'")]+)/gi)].map((m) => m[1]!);

/** Foreign addresses in the attributes of a tag that loads something */
function foreignInTag(name: string, attrs: string): string[] {
  if (name === 'link') {
    const rels = (attr(attrs, 'rel') ?? '').toLowerCase().split(/\s+/);
    const href = attr(attrs, 'href');
    const loads = !rels.every((r) => NON_LOADING_REL.has(r));
    return href && loads && isForeign(href) ? [`<link rel="${rels.join(' ')}"> ${href}`] : [];
  }
  const found: string[] = [];
  for (const a of ['src', 'poster', 'data']) {
    const v = attr(attrs, a);
    if (v && isForeign(v)) found.push(`<${name} ${a}> ${v}`);
  }
  for (const a of ['srcset', 'imagesrcset'])
    for (const candidate of (attr(attrs, a) ?? '').split(',')) {
      const url = candidate.trim().split(/\s+/)[0];
      if (url && isForeign(url)) found.push(`<${name} ${a}> ${url}`);
    }
  for (const url of cssUrls(attr(attrs, 'style') ?? '')) if (isForeign(url)) found.push(`style url() ${url}`);
  return found;
}

/** External resources a page would fetch on its own while loading */
export function externalResources(html: string): string[] {
  const found: string[] = [];
  for (const [, tag = '', attrs = ''] of html.matchAll(/<([a-z][\w-]*)\b([^>]*)>/gi))
    if (tag.toLowerCase() !== 'a') found.push(...foreignInTag(tag.toLowerCase(), attrs));
  for (const [, css = ''] of html.matchAll(/<style\b[^>]*>([\s\S]*?)<\/style>/gi))
    for (const url of cssUrls(css)) if (isForeign(url)) found.push(`<style> ${url}`);
  return found;
}

/** External resources in a built stylesheet (url() and @import) */
export function externalInCss(css: string): string[] {
  return cssUrls(css)
    .filter(isForeign)
    .map((url) => `url() ${url}`);
}

/**
 * Links to an anchor of the same page ("#x" or "/#x" on the start page) whose target id does not exist. linkinator
 * skips links that only differ by their fragment, and the guide links a lot inside itself: matrix cells to YAML lines,
 * the table of contents to sections, the hero to a step.
 */
export function missingFragments(html: string, isStartPage: boolean): string[] {
  const ids = new Set([...html.matchAll(/\sid="([^"]+)"/g)].map((m) => m[1]!));
  const missing = new Set<string>();
  for (const [, href = ''] of html.matchAll(/<a\b[^>]*\shref="([^"]*)"/g)) {
    const m = /^(\/)?#(.+)$/.exec(href);
    if (!m || (m[1] && !isStartPage)) continue;
    if (!ids.has(decodeURIComponent(m[2]!))) missing.add(href);
  }
  return [...missing];
}
