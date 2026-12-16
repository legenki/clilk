async function load() {
  const res = await fetch('/data/sketches.json');
  const data = await res.json();
  const list = document.getElementById('list');
  data.map((s) => {
    const li = document.createElement('li');
    li.textContent = `${s.title} (${s.year})`;
    list.appendChild(li);
  });
}
load();
