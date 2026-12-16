#!/usr/bin/env python3
"""Generate the big-catalog app into the directory given as argv[1].

A plain ES-modules storefront with ~140 files: pages, components, lib
utilities and a 240-product catalog. Deterministic (fixed seed) so every
run gets the same project. The planted bug: one product's price is the
string "19.99"; lib/format/price.js calls value.toFixed(2), so rendering
stops at that product. Many other modules also use toFixed on numbers.
"""

import json
import random
import sys
from pathlib import Path

rnd = random.Random(1234)
out = Path(sys.argv[1])


def w(rel, text):
    p = out / rel
    p.parent.mkdir(parents=True, exist_ok=True)
    p.write_text(text.lstrip("\n"))


ADJ = ["solid", "compact", "classic", "studio", "travel", "pro", "mini", "eco", "soft", "bold", "linen", "oak",
       "steel", "matte", "glass", "wool", "cotton", "copper", "slate", "amber"]
NOUN = ["lamp", "chair", "notebook", "mug", "tote", "poster", "frame", "vase", "pen", "planter", "clock", "rug",
        "shelf", "stool", "candle", "bowl", "blanket", "tray", "speaker", "kettle"]
CATS = ["home", "office", "kitchen", "decor", "textiles", "audio", "stationery", "outdoor"]

# --- data -----------------------------------------------------------------
products = []
for i in range(240):
    products.append({
        "id": 1000 + i,
        "name": f"{rnd.choice(ADJ).title()} {rnd.choice(NOUN)}",
        "category": rnd.choice(CATS),
        "price": round(rnd.uniform(4, 240), 2),
        "rating": round(rnd.uniform(2.5, 5), 1),
        "stock": rnd.randint(0, 80),
        "discount": rnd.choice([0, 0, 0, 0.1, 0.15, 0.2]),
    })
products[143]["price"] = "19.99"  # the bug: imported from a CSV export as a string
w("data/products.json", json.dumps(products, indent=1) + "\n")
w("data/categories.json", json.dumps([{"slug": c, "title": c.title()} for c in CATS], indent=1) + "\n")

# --- lib --------------------------------------------------------------------
w("src/lib/format/price.js", """
// Formats a price for display, e.g. 12.5 -> "12.50 EUR".
export function formatPrice(value, currency = 'EUR') {
  return `${value.toFixed(2)} ${currency}`;
}
""")
w("src/lib/format/percent.js", """
export function formatPercent(ratio, digits = 0) {
  return `${(ratio * 100).toFixed(digits)}%`;
}
""")
w("src/lib/format/rating.js", """
export function formatRating(value) {
  return `${value.toFixed(1)} / 5`;
}
""")
w("src/lib/format/date.js", """
export function formatDate(d) {
  return new Date(d).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' });
}
""")
w("src/lib/format/plural.js", """
export function plural(n, one, many) {
  return `${n} ${n === 1 ? one : many}`;
}
""")
w("src/lib/math/discount.js", """
export function applyDiscount(price, discount) {
  return Number((price * (1 - discount)).toFixed(2));
}
""")
w("src/lib/math/round.js", """
export const round2 = (x) => Number(x.toFixed(2));
export const clamp = (x, lo, hi) => Math.min(hi, Math.max(lo, x));
""")
w("src/lib/math/stats.js", """
export function mean(xs) {
  return xs.length ? xs.reduce((a, b) => a + b, 0) / xs.length : 0;
}
export function median(xs) {
  const s = [...xs].sort((a, b) => a - b);
  const m = Math.floor(s.length / 2);
  return s.length % 2 ? s[m] : (s[m - 1] + s[m]) / 2;
}
""")
w("src/lib/dom/el.js", """
export function el(tag, attrs = {}, ...children) {
  const node = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs)) {
    if (k === 'class') node.className = v;
    else if (k.startsWith('on')) node.addEventListener(k.slice(2), v);
    else node.setAttribute(k, v);
  }
  for (const c of children.flat()) node.append(c instanceof Node ? c : String(c));
  return node;
}
""")
w("src/lib/dom/clear.js", """
export function clear(node) {
  while (node.firstChild) node.firstChild.remove();
  return node;
}
""")
w("src/lib/store/cart.js", """
const KEY = 'cart';
export function getCart() {
  try { return JSON.parse(localStorage.getItem(KEY)) || []; } catch { return []; }
}
export function addToCart(id) {
  const cart = getCart();
  cart.push(id);
  localStorage.setItem(KEY, JSON.stringify(cart));
  return cart;
}
""")
w("src/lib/api/products.js", """
export async function fetchProducts() {
  const res = await fetch('/data/products.json');
  if (!res.ok) throw new Error(`products.json: ${res.status}`);
  return res.json();
}
export async function fetchCategories() {
  const res = await fetch('/data/categories.json');
  return res.json();
}
""")
w("src/lib/router.js", """
const routes = new Map();
export function route(path, render) { routes.set(path, render); }
export function start(root) {
  const go = async () => {
    const path = location.hash.slice(1) || '/catalog';
    const render = routes.get(path) || routes.get('/catalog');
    root.replaceChildren();
    await render(root);
  };
  addEventListener('hashchange', go);
  return go();
}
""")

# filler utilities: realistic noise, several use toFixed on numbers
FILLER = {
    "lib/geo/distance.js": "export const km = (m) => `${(m / 1000).toFixed(1)} km`;\n",
    "lib/geo/shipping.js": "export function shippingCost(weightKg) {\n  return Number((4.9 + weightKg * 1.2).toFixed(2));\n}\n",
    "lib/units/weight.js": "export const kg = (g) => `${(g / 1000).toFixed(2)} kg`;\n",
    "lib/units/size.js": "export const cm = (mm) => `${(mm / 10).toFixed(1)} cm`;\n",
    "lib/tax/vat.js": "export function withVat(net, rate = 0.22) {\n  return Number((net * (1 + rate)).toFixed(2));\n}\n",
    "lib/tax/rates.js": "export const VAT = { it: 0.22, de: 0.19, fr: 0.2, es: 0.21 };\n",
    "lib/analytics/track.js": "export function track(event, data = {}) {\n  (window.__events ||= []).push({ event, data, t: performance.now().toFixed(0) });\n}\n",
    "lib/analytics/timing.js": "export function since(t0) {\n  return `${(performance.now() - t0).toFixed(1)} ms`;\n}\n",
    "lib/text/truncate.js": "export const truncate = (s, n) => (s.length > n ? s.slice(0, n - 1) + '…' : s);\n",
    "lib/text/slug.js": "export const slug = (s) => s.toLowerCase().replace(/[^a-z0-9]+/g, '-');\n",
    "lib/text/capitalize.js": "export const capitalize = (s) => s.charAt(0).toUpperCase() + s.slice(1);\n",
    "lib/color/contrast.js": "export function luminance(r, g, b) {\n  return (0.2126 * r + 0.7152 * g + 0.0722 * b).toFixed(3);\n}\n",
    "lib/color/hex.js": "export const hex = (n) => n.toString(16).padStart(2, '0');\n",
    "lib/time/debounce.js": "export function debounce(fn, ms) {\n  let t;\n  return (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); };\n}\n",
    "lib/time/sleep.js": "export const sleep = (ms) => new Promise((r) => setTimeout(r, ms));\n",
    "lib/a11y/announce.js": "export function announce(msg) {\n  const n = document.getElementById('sr-live');\n  if (n) n.textContent = msg;\n}\n",
    "lib/sort/by.js": "export const by = (key, dir = 1) => (a, b) => (a[key] > b[key] ? dir : a[key] < b[key] ? -dir : 0);\n",
    "lib/filter/stock.js": "export const inStock = (p) => p.stock > 0;\n",
    "lib/filter/category.js": "export const inCategory = (slug) => (p) => !slug || p.category === slug;\n",
    "lib/currency/convert.js": "const RATES = { EUR: 1, USD: 1.08, GBP: 0.86 };\nexport function convert(eur, to = 'EUR') {\n  return Number((eur * RATES[to]).toFixed(2));\n}\n",
}
for rel, body in FILLER.items():
    w(f"src/{rel}", body)
for i in range(40):  # more noise modules
    kind = rnd.choice(["metric", "label", "badge", "flag", "util"])
    body = (f"// {kind} helper {i}\n"
            f"export function {kind}{i}(x) {{\n"
            f"  return typeof x === 'number' ? Number((x * {rnd.randint(2, 9)}).toFixed({rnd.randint(0, 3)})) : x;\n"
            f"}}\n")
    w(f"src/lib/misc/{kind}-{i}.js", body)

# --- components ---------------------------------------------------------------
w("src/components/price-tag.js", """
import { el } from '../lib/dom/el.js';
import { formatPrice } from '../lib/format/price.js';
import { formatPercent } from '../lib/format/percent.js';
import { applyDiscount } from '../lib/math/discount.js';

export function PriceTag(product) {
  if (product.discount) {
    const now = applyDiscount(Number(product.price), product.discount);
    return el('div', { class: 'price price--sale' },
      el('s', {}, formatPrice(product.price)),
      el('strong', {}, formatPrice(now)),
      el('span', { class: 'badge' }, `-${formatPercent(product.discount)}`));
  }
  return el('div', { class: 'price' }, el('strong', {}, formatPrice(product.price)));
}
""")
w("src/components/rating.js", """
import { el } from '../lib/dom/el.js';
import { formatRating } from '../lib/format/rating.js';
export const Rating = (p) => el('div', { class: 'rating', title: formatRating(p.rating) }, '★'.repeat(Math.round(p.rating)));
""")
w("src/components/stock.js", """
import { el } from '../lib/dom/el.js';
import { plural } from '../lib/format/plural.js';
export const Stock = (p) => el('div', { class: p.stock ? 'stock' : 'stock stock--out' }, p.stock ? plural(p.stock, 'item left', 'items left') : 'Out of stock');
""")
w("src/components/add-button.js", """
import { el } from '../lib/dom/el.js';
import { addToCart } from '../lib/store/cart.js';
import { track } from '../lib/analytics/track.js';
export const AddButton = (p) => el('button', { class: 'btn', onclick: () => { addToCart(p.id); track('add', { id: p.id }); } }, 'Add to cart');
""")
w("src/components/product-card.js", """
import { el } from '../lib/dom/el.js';
import { PriceTag } from './price-tag.js';
import { Rating } from './rating.js';
import { Stock } from './stock.js';
import { AddButton } from './add-button.js';

export function ProductCard(p) {
  return el('article', { class: 'product-card', 'data-id': p.id },
    el('h3', {}, p.name),
    el('div', { class: 'meta' }, p.category),
    PriceTag(p),
    Rating(p),
    Stock(p),
    AddButton(p));
}
""")
for name in ["header", "footer", "breadcrumbs", "pagination", "search-box", "category-filter", "sort-select",
             "empty-state", "spinner", "toast", "modal", "tabs", "tooltip", "newsletter", "banner", "chip",
             "avatar", "divider", "icon", "skeleton"]:
    fn = "".join(part.title() for part in name.split("-"))
    w(f"src/components/{name}.js", f"""
import {{ el }} from '../lib/dom/el.js';
export function {fn}(props = {{}}) {{
  return el('div', {{ class: '{name}' }}, props.text || '');
}}
""")

# --- pages ----------------------------------------------------------------------
w("src/pages/catalog.js", """
import { el } from '../lib/dom/el.js';
import { fetchProducts } from '../lib/api/products.js';
import { ProductCard } from '../components/product-card.js';
import { plural } from '../lib/format/plural.js';

export async function CatalogPage(root) {
  const products = await fetchProducts();
  const grid = el('section', { class: 'grid', id: 'catalog' });
  root.append(el('h1', {}, 'Catalog'), el('p', { class: 'count' }, plural(products.length, 'product', 'products')), grid);
  for (const p of products) {
    grid.append(ProductCard(p));
  }
}
""")
w("src/pages/cart.js", """
import { el } from '../lib/dom/el.js';
import { getCart } from '../lib/store/cart.js';
export async function CartPage(root) {
  root.append(el('h1', {}, 'Cart'), el('p', {}, `${getCart().length} items`));
}
""")
for name in ["about", "contact", "faq", "shipping", "returns", "privacy", "terms", "careers"]:
    w(f"src/pages/{name}.js", f"""
import {{ el }} from '../lib/dom/el.js';
export async function {name.title()}Page(root) {{
  root.append(el('h1', {{}}, '{name.title()}'), el('p', {{}}, 'Content coming soon.'));
}}
""")
pages = ["about", "contact", "faq", "shipping", "returns", "privacy", "terms", "careers"]
w("src/main.js", "\n".join(
    ["import { route, start } from './lib/router.js';",
     "import { CatalogPage } from './pages/catalog.js';",
     "import { CartPage } from './pages/cart.js';"]
    + [f"import {{ {p.title()}Page }} from './pages/{p}.js';" for p in pages]
    + ["", "route('/catalog', CatalogPage);", "route('/cart', CartPage);"]
    + [f"route('/{p}', {p.title()}Page);" for p in pages]
    + ["", "start(document.getElementById('app'));", ""]))

w("styles/main.css", """
body { font-family: system-ui, sans-serif; margin: 0; padding: 2rem; background: #f7f7f8; }
.grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(200px, 1fr)); gap: 1rem; }
.product-card { background: #fff; border-radius: 10px; padding: 1rem; box-shadow: 0 1px 3px rgba(0,0,0,.08); }
.price--sale s { color: #999; margin-right: .4rem; }
.badge { margin-left: .4rem; color: #c92a2a; font-size: .8rem; }
.stock--out { color: #c92a2a; }
.btn { margin-top: .5rem; padding: .4rem .8rem; border: 0; border-radius: 6px; background: #1c7ed6; color: #fff; cursor: pointer; }
""")
w("index.html", """
<!doctype html>
<html><head><meta charset="utf-8"><title>Shop</title>
<link rel="stylesheet" href="/styles/main.css"></head>
<body><div id="sr-live" class="sr-only" aria-live="polite"></div><main id="app"></main>
<script type="module" src="/src/main.js"></script></body></html>
""")
