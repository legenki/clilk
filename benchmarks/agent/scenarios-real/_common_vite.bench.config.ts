// Benchmark wrapper around the project's own vite.config.ts: keep Vite's cache
// inside this checkout and let it serve dependencies from the shared
// node_modules (a symlink to the real project's). Nothing else changes.
import { defineConfig, mergeConfig } from 'vite'
import base from './vite.config'

export default mergeConfig(base, defineConfig({
  cacheDir: '.vite-cache',
  server: { fs: { allow: [process.cwd(), process.env.BENCH_DEPS_DIR || process.cwd()] } },
}))
