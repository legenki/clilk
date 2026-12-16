export async function loadImages() {
  const res = await fetch('/data/images.json');
  if (!res.ok) throw new Error(`images.json: ${res.status}`);
  return res.json();
}
