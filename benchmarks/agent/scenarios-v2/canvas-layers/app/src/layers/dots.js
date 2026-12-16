import { palette } from '../palette.js';

export const dots = {
  name: 'dots',
  z: 1,
  draw(ctx, { size, cols, rows, margin, dotRadius }) {
    const stepX = (size - margin * 2) / (cols - 1);
    const stepY = (size - margin * 2) / (rows - 1);
    for (let j = 0; j < rows; j++) {
      for (let i = 0; i < cols; i++) {
        const x = margin + i * stepX;
        const y = margin + j * stepY;
        const g = ctx.createRadialGradient(x - 5, y - 5, 2, x, y, dotRadius);
        g.addColorStop(0, palette.dotHighlight);
        g.addColorStop(1, palette.dot);
        ctx.fillStyle = g;
        ctx.beginPath();
        ctx.arc(x, y, dotRadius, 0, Math.PI * 2);
        ctx.fill();
      }
    }
  },
};
