// Tiny tokenizers for the two kinds of text the guide shows line by line: the desired state (YAML in flow style) and
// fwcheck's console output. Enough to colour them; the content itself stays plain text.

export type Token = {
  kind: 'text' | 'comment' | 'key' | 'bool' | 'name' | 'ok' | 'fail' | 'skip' | 'muted';
  text: string;
};

/** Splits a line at its comment: '#' at the start or after a space, outside quotes */
function splitComment(line: string): [string, string] {
  let quoted = false;
  for (let i = 0; i < line.length; i++) {
    const c = line[i];
    if (c === '"') quoted = !quoted;
    if (c === '#' && !quoted && (i === 0 || line[i - 1] === ' ')) return [line.slice(0, i), line.slice(i)];
  }
  return [line, ''];
}

/** Tokens of one YAML line: keys, true/false, zone:, gateway and internet stand out, comments are muted */
export function yamlTokens(line: string): Token[] {
  const [code, comment] = splitComment(line);
  const tokens: Token[] = [];
  const re = /([\w-]+(?: [\w-]+)*)(?=:(?:\s|$))|\b(true|false)\b|\b(zone:[\w-]+|gateway|internet)\b/g;
  let last = 0;
  for (const m of code.matchAll(re)) {
    if (m.index > last) tokens.push({ kind: 'text', text: code.slice(last, m.index) });
    tokens.push({ kind: m[1] ? 'key' : m[2] ? 'bool' : 'name', text: m[0] });
    last = m.index + m[0].length;
  }
  if (last < code.length) tokens.push({ kind: 'text', text: code.slice(last) });
  if (comment) tokens.push({ kind: 'comment', text: comment });
  return tokens;
}

/** Tokens of a line of fwcheck output: ok, FAIL and skip as statuses, the reason of a failed or skipped test muted */
export function outputTokens(line: string): Token[] {
  const m = /^( {2})(ok|FAIL|skip)(\b.*?)(: .+)?$/.exec(line);
  if (!m) return [{ kind: 'text', text: line }];
  const kind = m[2] === 'ok' ? 'ok' : m[2] === 'FAIL' ? 'fail' : 'skip';
  const tokens: Token[] = [
    { kind: 'text', text: m[1]! },
    { kind, text: m[2]! },
    { kind: 'text', text: m[3]! },
  ];
  if (m[4]) tokens.push({ kind: kind === 'fail' ? 'fail' : 'muted', text: m[4] });
  return tokens;
}
