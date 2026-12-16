import { palette } from '../palette.js';

export const background = {
  name: 'background',
  z: 0,
  draw(ctx, { size }) {
    ctx.fillStyle = palette.background;
    ctx.fillRect(0, 0, size, size);
  },
};
