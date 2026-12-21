import { describe, expect, it } from 'vitest';
import { CUBE_VIEWBOX } from './cube';
import { cubeBody, iconSvg } from './icon';

describe('site icon', () => {
  it('is an SVG, sized only on request', () => {
    expect(iconSvg()).toMatch(/^<svg xmlns="http:\/\/www.w3.org\/2000\/svg" viewBox="[^"]+">.+<\/svg>$/);
    expect(iconSvg()).toContain(`viewBox="${CUBE_VIEWBOX}"`);
    expect(iconSvg(32)).toContain(' width="32" height="32"');
  });

  it('draws the fwcheck cube, not the grass block of larmic.de', () => {
    expect(iconSvg()).toContain(cubeBody('fire'));
    expect(cubeBody('fire')).not.toBe(cubeBody('grass'));
  });

  it.each(['fire', 'grass'] as const)('%s: three shaded faces', (cube) => {
    expect(cubeBody(cube).match(/<g transform="matrix\(/g)).toHaveLength(3);
  });
});
