let count = 0;
const button = document.getElementById('inc');
const value = document.getElementById('value');
button.addEventListener('click', () => {
  count += 1;
  value.textContent = String(count);
});
