// Favicon: the fwcheck cube, built with the voxel code of larmic.de at build time (like larmic.de's grass block).
import { iconSvg } from '../lib/voxel/icon';

export function GET() {
  return new Response(iconSvg(), { headers: { 'Content-Type': 'image/svg+xml' } });
}
