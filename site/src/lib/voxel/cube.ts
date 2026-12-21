// Geometry of a voxel cube in 2:1 dimetric projection, taken from larmic.de (src/lib/voxel). A cube is 80 wide and
// 84.8 high: a rhombus on top (80 × 40), below it the two visible sides (44.8 high each).

export type Matrix = [number, number, number, number, number, number];

const CUBE_W = 80;
const CUBE_H = 84.8;
const HALF_W = CUBE_W / 2; // 40
const STEP_Y = 20; // half the height of the rhombus
const LEVEL = CUBE_H - 2 * STEP_Y; // 44.8: height of a side = one level
export const CUBE_VIEWBOX = `0 0 ${CUBE_W} ${CUBE_H}`;

// Matrices that put an 8×8 texture on the three visible faces (one texel = 1/8 of an edge)
const TEXELS = 8;
export const FACE_TOP: Matrix = [HALF_W / TEXELS, STEP_Y / TEXELS, -HALF_W / TEXELS, STEP_Y / TEXELS, HALF_W, 0];
export const FACE_LEFT: Matrix = [HALF_W / TEXELS, STEP_Y / TEXELS, 0, LEVEL / TEXELS, 0, STEP_Y];
export const FACE_RIGHT: Matrix = [HALF_W / TEXELS, -STEP_Y / TEXELS, 0, LEVEL / TEXELS, HALF_W, 2 * STEP_Y];
