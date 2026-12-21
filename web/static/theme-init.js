(function () {
  'use strict';
  var html = document.documentElement;
  var key = (document.currentScript && document.currentScript.getAttribute('data-storage-key')) || 'meninx-theme';
  var saved = null;
  try { saved = localStorage.getItem(key); } catch (_) {}
  if (saved === 'dark' || saved === 'light') {
    html.setAttribute('data-theme', saved);
  } else if (window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches) {
    html.setAttribute('data-theme', 'dark');
  } else {
    html.setAttribute('data-theme', 'light');
  }
})();
