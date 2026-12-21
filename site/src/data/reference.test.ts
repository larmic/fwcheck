// Guard: the guide documents exactly the configuration and the commands the Go code has.
import { readFileSync, readdirSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { COMMANDS, ENV_VARS } from './reference.ts';

const repo = join(import.meta.dirname, '../../..');
const configGo = readFileSync(join(repo, 'config.go'), 'utf8');
const commandsGo = readFileSync(join(repo, 'commands.go'), 'utf8');

/** The Go sources of fwcheck (without tests): the root package and everything under internal/ */
const goSources = () =>
  [
    ...readdirSync(repo).map((f) => join(repo, f)),
    ...readdirSync(join(repo, 'internal'), { recursive: true, encoding: 'utf8' }).map((f) => join(repo, 'internal', f)),
  ].filter((f) => f.endsWith('.go') && !f.endsWith('_test.go'));

/** Variables the code reads: every quoted "FWCHECK_...", e.g. getenv("FWCHECK_...") or envOr(getenv, "FWCHECK_...", ...) */
const variablesInCode = () =>
  [
    ...new Set(
      goSources().flatMap((f) => [...readFileSync(f, 'utf8').matchAll(/"(FWCHECK_[A-Z_]+)"/g)].map((m) => m[1]!)),
    ),
  ].sort();

/** Defaults as config.go documents them: `//\tFWCHECK_X  text (default "y")` or (default 16) */
const defaultsInCode = () =>
  new Map(
    [...configGo.matchAll(/^\/\/\t(FWCHECK_[A-Z_]+)\s.*\(default (?:"([^"]+)"|(\d+))/gm)].map((m) => [
      m[1]!,
      m[2] ?? m[3]!,
    ]),
  );

describe('configuration reference', () => {
  it('lists every FWCHECK_* variable of the Go code, and no other', () => {
    expect(goSources()).toContain(join(repo, 'config.go'));
    expect(ENV_VARS.map((v) => v.name).sort()).toEqual(variablesInCode());
  });
  it('has the defaults of config.go', () => {
    const defaults = defaultsInCode();
    for (const v of ENV_VARS) expect(v.default, v.name).toBe(defaults.get(v.name));
  });
  it('marks exactly the variables config.go requires', () => {
    const required = [...configGo.matchAll(/"(FWCHECK_[A-Z_]+) is required"/g)].map((m) => m[1]).sort();
    expect(
      ENV_VARS.filter((v) => v.required)
        .map((v) => v.name)
        .sort(),
    ).toEqual(required);
  });
});

describe('command list', () => {
  it('lists every command of commands.go in the same order, with the same arguments', () => {
    const inCode = [...commandsGo.matchAll(/\{\s*name:\s+"(\w+)",(?:\s*args:\s+"([^"]*)",)?/g)].map((m) => ({
      name: m[1],
      args: m[2],
    }));
    expect(inCode.length).toBeGreaterThan(5);
    expect(COMMANDS.map((c) => ({ name: c.name, args: c.args }))).toEqual(inCode);
  });
});
