// Guard: the units the guide shows for an install by hand are those of the package (packaging/), only with the
// binary in /usr/local/bin instead of /usr/bin.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { describe, expect, it } from 'vitest';
import { FWCHECK_TIMER, FWCHECK_UNIT } from './setup.ts';

const packaging = join(import.meta.dirname, '../../../packaging');
const unitFile = (name: string) => readFileSync(join(packaging, name), 'utf8');
/** The unit as the guide shows it, without its first line, a comment naming the file */
const body = (shown: string) => shown.split('\n').slice(1).join('\n');

describe('the units for an install by hand', () => {
  it('is the service of the package, with the binary in /usr/local/bin', () => {
    expect(FWCHECK_UNIT.split('\n')[0]).toBe('# /etc/systemd/system/fwcheck.service');
    expect(body(FWCHECK_UNIT)).toBe(
      unitFile('fwcheck.service').replace('ExecStart=/usr/bin/fwcheck', 'ExecStart=/usr/local/bin/fwcheck'),
    );
  });
  it('is the timer of the package', () => {
    expect(FWCHECK_TIMER.split('\n')[0]).toBe('# /etc/systemd/system/fwcheck.timer');
    expect(body(FWCHECK_TIMER)).toBe(unitFile('fwcheck.timer'));
  });
});
