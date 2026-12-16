export function renderGrid(root, images) {
  root.className = 'gallery';
  for (const img of images) {
    const fig = document.createElement('figure');
    fig.className = 'gallery-item';
    fig.innerHTML = `<div class="thumb" style="background:${img.thumbnail.color}"></div><figcaption>${img.title}</figcaption>`;
    root.appendChild(fig);
  }
}
