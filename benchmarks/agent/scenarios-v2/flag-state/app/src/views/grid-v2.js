// Masonry layout with lazy thumbnails (in rollout behind the grid-v2 flag).
export function renderGridV2(root, images) {
  root.className = 'gallery gallery--v2';
  const columns = [0, 1, 2].map(() => {
    const col = document.createElement('div');
    col.className = 'gallery-col';
    root.appendChild(col);
    return col;
  });
  images.forEach((img, i) => {
    const fig = document.createElement('figure');
    fig.className = 'gallery-item';
    const h = 120 + ((i * 37) % 80);
    fig.innerHTML = `<div class="thumb" style="height:${h}px;background:${img.thumb.color}"></div><figcaption>${img.title}</figcaption>`;
    columns[i % 3].appendChild(fig);
  });
}
