// The site icon and logo: the fwcheck cube (a block of brick wall with flames on top), as SVG. favicon.svg is built
// from it; the header draws the same cube inline (VoxelCube.astro).
import { CUBE_VIEWBOX } from './cube';
import { cubeFaces } from './render';
import { FIRE_SIDE, FIRE_TOP, GRASS_SIDE, GRASS_TOP, PAL_FIRE, PAL_GRASS } from './textures';

export type Cube = 'fire' | 'grass';

/** The visible faces of a cube, for an <svg viewBox={CUBE_VIEWBOX}> */
export function cubeBody(cube: Cube): string {
  return cube === 'fire'
    ? cubeFaces(FIRE_TOP, FIRE_SIDE, FIRE_SIDE, PAL_FIRE)
    : cubeFaces(GRASS_TOP, GRASS_SIDE, GRASS_SIDE, PAL_GRASS);
}

/** The fwcheck cube as a standalone SVG file, sized only on request */
export function iconSvg(size?: number): string {
  const dims = size ? ` width="${size}" height="${size}"` : '';
  return `<svg xmlns="http://www.w3.org/2000/svg"${dims} viewBox="${CUBE_VIEWBOX}">${cubeBody('fire')}</svg>`;
}
