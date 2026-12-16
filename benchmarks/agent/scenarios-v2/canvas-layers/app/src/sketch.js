import { config } from './config.js';
import { createRenderer } from './renderer.js';
import { background } from './layers/background.js';
import { dots } from './layers/dots.js';
import { vignette } from './layers/vignette.js';

const canvas = document.getElementById('sketch');
const ctx = canvas.getContext('2d');

const renderer = createRenderer(ctx, config)
  .add(vignette)
  .add(dots)
  .add(background);

requestAnimationFrame(() => renderer.render());
