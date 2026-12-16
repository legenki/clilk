import { isEnabled } from './lib/flags.js';
import { loadImages } from './lib/api.js';
import { renderGrid } from './views/grid.js';
import { renderGridV2 } from './views/grid-v2.js';

const root = document.getElementById('gallery');
const images = await loadImages();

if (isEnabled('grid-v2')) {
  renderGridV2(root, images);
} else {
  renderGrid(root, images);
}
