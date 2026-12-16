import { palette } from '../palette.js';

export const vignette = {
  name: 'vignette',
  z: 2,
  draw(ctx, { size, vignette: strength }) {
    const g = ctx.createRadialGradient(size / 2, size / 2, size * 0.25, size / 2, size / 2, size * 0.75);
    g.addColorStop(0, `rgba(${palette.vignette}, 0)`);
    g.addColorStop(1, `rgba(${palette.vignette}, ${strength})`);
    ctx.fillStyle = g;
    ctx.fillRect(0, 0, size, size);
  },
};
