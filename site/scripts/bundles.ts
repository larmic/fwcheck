// Logic of the bundle gate (npm run verify:bundles), pure and without the file system so it can be tested.
// Finds the JavaScript a built page fetches while loading: the scripts in the HTML and everything they import
// statically. Dynamic imports (`import("...")`) do not count, they load later and only when needed.

export type Rule = {
  name: string;
  pages: RegExp; // which pages (path relative to dist, e.g. "index.html")
  budget: number; // at most this many bytes of JavaScript while loading
};

/** Scripts a page loads: <script src> and <link rel="modulepreload"> */
export function scriptsOf(html: string): string[] {
  const out = new Set<string>();
  for (const m of html.matchAll(/<script\b[^>]*\bsrc="([^"]+\.js)"/g)) out.add(m[1]!);
  for (const m of html.matchAll(/<link\b[^>]*\brel="modulepreload"[^>]*\bhref="([^"]+\.js)"/g)) out.add(m[1]!);
  return [...out];
}

/** Inline scripts of a page (their bytes count as well) */
export function inlineScripts(html: string): string[] {
  return [...html.matchAll(/<script\b(?![^>]*\bsrc=)(?![^>]*type="application\/ld\+json")[^>]*>([\s\S]*?)<\/script>/g)]
    .map((m) => m[1]!)
    .filter((code) => code.trim() !== '');
}

/** Static, relative imports of a (possibly minified) module; `import("...")` is left out */
export function staticImports(code: string): string[] {
  const out = new Set<string>();
  for (const m of code.matchAll(/\bimport\s*(?:[\w$*{}\s,]+?\s*from\s*)?["'](\.{1,2}\/[^"']+\.js)["']/g))
    out.add(m[1]!);
  for (const m of code.matchAll(/\bexport\s*(?:\*|\{[^}]*\})\s*from\s*["'](\.{1,2}\/[^"']+\.js)["']/g)) out.add(m[1]!);
  return [...out];
}

const resolve = (from: string, spec: string) => {
  const parts = from.split('/').slice(0, -1);
  for (const p of spec.split('/')) {
    if (p === '..') parts.pop();
    else if (p !== '.') parts.push(p);
  }
  return parts.join('/');
};

/** Every module fetched while a page loads (paths like "/_astro/x.js") */
export function loaded(html: string, read: (path: string) => string | null): string[] {
  const seen = new Set<string>();
  const queue = scriptsOf(html).filter((s) => s.startsWith('/'));
  while (queue.length) {
    const file = queue.shift()!;
    if (seen.has(file)) continue;
    seen.add(file);
    const code = read(file);
    if (code !== null) for (const spec of staticImports(code)) queue.push(resolve(file, spec));
  }
  return [...seen];
}

const bytes = (s: string) => new TextEncoder().encode(s).length;

/** Problems of a page with the rules (empty = all good) */
export function check(page: string, html: string, read: (path: string) => string | null, rules: Rule[]): string[] {
  const files = loaded(html, read);
  const problems: string[] = [];
  for (const rule of rules) {
    if (!rule.pages.test(page)) continue;
    let total = inlineScripts(html).reduce((sum, code) => sum + bytes(code), 0);
    for (const f of files) {
      const code = read(f);
      if (code === null) problems.push(`${page}: ${f} is missing in dist`);
      else total += bytes(code);
    }
    if (total > rule.budget)
      problems.push(`${page}: ${total} bytes of JavaScript while loading, ${rule.budget} allowed ("${rule.name}")`);
  }
  return problems;
}
