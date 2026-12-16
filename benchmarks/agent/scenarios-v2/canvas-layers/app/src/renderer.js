// Draws layers back to front: lower z first, so higher z ends up on top.
export function createRenderer(ctx, config) {
  const layers = [];
  return {
    add(layer) {
      layers.push(layer);
      return this;
    },
    render() {
      const ordered = [...layers].sort((a, b) => b.z - a.z);
      for (const layer of ordered) {
        ctx.save();
        layer.draw(ctx, config);
        ctx.restore();
      }
    },
  };
}
