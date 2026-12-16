// Feature flags can be switched on per browser while a feature is in rollout:
//   localStorage.setItem('feature:<name>', 'on')
export function isEnabled(name) {
  try {
    return localStorage.getItem(`feature:${name}`) === 'on';
  } catch {
    return false;
  }
}
