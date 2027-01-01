'use strict';

(() => {
  const storageKey = 'networkMapper.theme';
  const root = document.documentElement;
  const system = matchMedia('(prefers-color-scheme: dark)');
  const choices = ['light', 'dark', 'system'];

  function preferredTheme() {
    try {
      const saved = localStorage.getItem(storageKey);
      if (choices.includes(saved)) return saved;
    } catch {
      // Storage can be unavailable in restricted browser contexts.
    }
    return 'system';
  }

  let preference = preferredTheme();

  function applyTheme() {
    const theme = preference === 'system' ? (system.matches ? 'dark' : 'light') : preference;
    const changed = root.dataset.theme !== theme;
    root.dataset.theme = theme;
    document.querySelector('meta[name="theme-color"]').content = theme === 'dark' ? '#101817' : '#fafbfc';
    const input = document.getElementById('theme-' + preference);
    if (input) input.checked = true;
    if (changed) window.dispatchEvent(new Event("networkmapper-themechange"));
  }

  applyTheme();
  document.addEventListener('DOMContentLoaded', applyTheme, {once: true});
  system.addEventListener('change', () => {
    if (preference === 'system') applyTheme();
  });
  window.addEventListener('storage', event => {
    if (event.key !== storageKey && event.key !== null) return;
    preference = preferredTheme();
    applyTheme();
  });
  document.addEventListener('change', event => {
    const input = event.target;
    if (!(input instanceof HTMLInputElement) || input.name !== 'theme' || !choices.includes(input.value)) return;
    preference = input.value;
    try {
      localStorage.setItem(storageKey, preference);
    } catch {
      // The active page can still honor the selected theme.
    }
    applyTheme();
  });
})();

