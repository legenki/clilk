const form = document.getElementById('settings');
const status = document.getElementById('status');

document.getElementById('save').addEventListener('click', () => {
  const data = Object.fromEntries(new FormData(form));
  localStorage.setItem('sketch-settings', JSON.stringify(data));
  status.textContent = 'Saved';
  window.toast('Settings saved');
});
