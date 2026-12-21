// Pixel grids of the voxel graphics, in the style of larmic.de (src/lib/voxel/textures.ts there): 8×8 textures.
// Every letter of a row is one pixel; the palette maps it to colour layers [colour, opacity].
//   - FIRE_*: the fwcheck cube, a block of brick wall with flames on top (logo in the header, favicon)
//   - GRASS_*: the grass block of larmic.de, unchanged (the way back to larmic.de in the footer)

type Layer = [string, number];
export type Palette = Record<string, Layer[]>;
export type Grid = string[];

export const GRASS_SIDE: Grid = [
  'GlGGGGlG',
  'GGgGlGGg',
  'gDGgDGgD',
  'DDDDdDDD',
  'DdDeDDDd',
  'DDDDDDeD',
  'eDdDDdDD',
  'DDDDeDDD',
];
export const GRASS_TOP: Grid = [
  'GgGGlGGG',
  'GGGgGGGl',
  'lGGGGgGG',
  'GGgGGGGG',
  'GGGGlGgG',
  'GgGGGGGG',
  'GGGlGGgG',
  'gGGGGlGG',
];
export const PAL_GRASS: Palette = {
  G: [['#6dbd47', 1]],
  g: [['#58a73a', 1]],
  l: [['#88d45c', 1]],
  D: [['#9b6a43', 1]],
  d: [['#7d5232', 1]],
  e: [['#b27f53', 1]],
};

// Flames licking over the top edge, then a running bond: courses of brick between rows of mortar, the joints of every
// second course offset by half a brick
export const FIRE_SIDE: Grid = [
  'FyFfFYfF',
  'fRFRMfRF',
  'RoRRMRRr',
  'MmMMMMmM',
  'MRRoRRrR',
  'mRrRRRRo',
  'MMmMMMMm',
  'RRrRMoRR',
];
// Flames on the top course: gold in the middle, orange and red towards the edges
export const FIRE_TOP: Grid = [
  'RfRFfRoR',
  'fFFYFFfR',
  'RFYyYFFf',
  'FFyYYyFR',
  'fFYYyYFf',
  'RFFyYFFR',
  'oRfFFfRf',
  'RoRfRRoR',
];
export const PAL_FIRE: Palette = {
  R: [['#b4472e', 1]],
  r: [['#983823', 1]],
  o: [['#c85a3a', 1]],
  M: [['#ddd5c4', 1]],
  m: [['#c4bba9', 1]],
  f: [['#d9473a', 1]],
  F: [['#f39a3d', 1]],
  Y: [['#f0a531', 1]],
  y: [['#ffd47e', 1]],
};
