(function () {
  'use strict';

  // 1. Theme toggle (synced with html[data-theme="dark"] / "light" and prefers-color-scheme).
  var htmlEl = document.documentElement;
  var savedTheme = null;
  try { savedTheme = localStorage.getItem('meninx-theme'); } catch (_) {}
  if (savedTheme === 'dark' || savedTheme === 'light') {
    htmlEl.setAttribute('data-theme', savedTheme);
  } else if (!htmlEl.getAttribute('data-theme')) {
    var prefersDark = window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches;
    htmlEl.setAttribute('data-theme', prefersDark ? 'dark' : 'light');
  }

  // Fallback for BYO stylesheets that set background-color on <html> instead of <body>.
  function syncSurfaceFallback() {
    htmlEl.style.removeProperty('--mx-bg');
    var rootStyle = window.getComputedStyle(htmlEl);
    if (rootStyle.getPropertyValue('--mx-bg').trim()) return;
    var bodyBg = window.getComputedStyle(document.body).backgroundColor;
    if (!bodyBg || bodyBg === 'transparent' || bodyBg === 'rgba(0, 0, 0, 0)') {
      var htmlBg = rootStyle.backgroundColor;
      if (htmlBg && htmlBg !== 'transparent' && htmlBg !== 'rgba(0, 0, 0, 0)') {
        htmlEl.style.setProperty('--mx-bg', htmlBg);
      }
    }
  }

  var themeBtn = document.getElementById('meninx-theme-toggle');
  function syncThemeBtn() {
    if (!themeBtn) return;
    var isDark = htmlEl.getAttribute('data-theme') === 'dark';
    themeBtn.setAttribute('aria-pressed', isDark ? 'true' : 'false');
    themeBtn.textContent = isDark ? 'Light' : 'Dark';
  }
  syncThemeBtn();
  syncSurfaceFallback();

  if (themeBtn) {
    themeBtn.addEventListener('click', function () {
      var next = htmlEl.getAttribute('data-theme') === 'dark' ? 'light' : 'dark';
      htmlEl.setAttribute('data-theme', next);
      try { localStorage.setItem('meninx-theme', next); } catch (_) {}
      syncThemeBtn();
      syncSurfaceFallback();
      renderMermaidDiagrams();
    });
  }

  if (window.matchMedia) {
    var darkMedia = window.matchMedia('(prefers-color-scheme: dark)');
    var onOSThemeChange = function (e) {
      var stored = null;
      try { stored = localStorage.getItem('meninx-theme'); } catch (_) {}
      if (stored === 'dark' || stored === 'light') return;
      htmlEl.setAttribute('data-theme', e.matches ? 'dark' : 'light');
      syncThemeBtn();
      syncSurfaceFallback();
      renderMermaidDiagrams();
    };
    if (typeof darkMedia.addEventListener === 'function') {
      darkMedia.addEventListener('change', onOSThemeChange);
    }
  }

  // 2. Auto-follow toggle (persisted in localStorage when available).
  var followBtn = document.getElementById('meninx-follow-toggle');
  var autoFollowState = false;
  var autoFollowStorageWritable = true;
  try { autoFollowState = localStorage.getItem('meninx-autofollow') === '1'; } catch (_) { autoFollowStorageWritable = false; }
  var isAutoFollow = function () {
    if (!autoFollowStorageWritable) return autoFollowState;
    try { return localStorage.getItem('meninx-autofollow') === '1'; } catch (_) { return autoFollowState; }
  };
  var syncFollowBtn = function () {
    if (!followBtn) return;
    var active = isAutoFollow();
    followBtn.setAttribute('aria-pressed', active ? 'true' : 'false');
    followBtn.textContent = 'Follow';
    followBtn.title = active ? 'Auto-follow saved files (On)' : 'Auto-follow saved files (Off)';
  };
  syncFollowBtn();
  if (followBtn) {
    followBtn.addEventListener('click', function () {
      autoFollowState = !isAutoFollow();
      try { localStorage.setItem('meninx-autofollow', autoFollowState ? '1' : '0'); } catch (_) { autoFollowStorageWritable = false; }
      syncFollowBtn();
    });
  }

  // 3. Server-Sent Events live-reload.
  if (window.EventSource) {
    try {
      var es = new EventSource('/events');
      es.addEventListener('reload', function (ev) {
        var data = {};
        try { data = JSON.parse(ev.data || '{}'); } catch (_) {}
        if (isAutoFollow() && data.url && data.url !== window.location.pathname) {
          window.location.assign(data.url);
          return;
        }
        window.location.reload();
      });
    } catch (_) {}
  }

  // 4. Global instant search modal (Cmd+K / Ctrl+K / "/").
  var dialog = document.getElementById('meninx-search-dialog');
  var openSearchBtn = document.getElementById('meninx-open-search');
  var input = document.getElementById('meninx-search-input');
  var scopeChk = document.getElementById('meninx-search-scope');
  var entriesChk = document.getElementById('meninx-search-entries');
  var regexChk = document.getElementById('meninx-search-regex');
  var resultsEl = document.getElementById('meninx-search-results');
  var debounceTimer = null;
  var selectedIdx = -1;

  function openSearch() {
    if (!dialog) return;
    if (!dialog.open) dialog.showModal();
    if (input) {
      input.focus();
      input.select();
    }
  }

  if (openSearchBtn) {
    openSearchBtn.addEventListener('click', openSearch);
  }
  if (dialog) {
    dialog.addEventListener('click', function (e) {
      if (e.target === dialog) dialog.close();
    });
  }

  document.addEventListener('keydown', function (e) {
    if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === 'k') {
      e.preventDefault();
      openSearch();
      return;
    }
    if (e.key === '/' && !e.metaKey && !e.ctrlKey && !e.altKey) {
      var tag = (document.activeElement && document.activeElement.tagName) || '';
      if (tag !== 'INPUT' && tag !== 'TEXTAREA' && tag !== 'SELECT') {
        e.preventDefault();
        openSearch();
      }
    }
  });

  function extractLiteralTerms(rawQuery) {
    if (!rawQuery) return [];
    var seen = Object.create(null);
    var terms = [];
    rawQuery.split(/\s+/).forEach(function (tok) {
      var low = tok.toLowerCase();
      if (!tok || low.indexOf('in:') === 0 || low.indexOf('collection:') === 0 ||
          low.indexOf('tag:') === 0 || low.indexOf('since:') === 0 || low.indexOf('until:') === 0) {
        return;
      }
      var matches = tok.match(/[\p{L}\p{N}]+/gu) || [];
      matches.forEach(function (part) {
        var key = part.toLowerCase();
        if (key && !seen[key]) {
          seen[key] = true;
          terms.push(key);
        }
      });
    });
    terms.sort(function (a, b) { return b.length - a.length; });
    return terms;
  }

  function findLiteralSpans(text, lowerTerms) {
    if (!text || !lowerTerms || lowerTerms.length === 0) return null;
    var low = text.toLowerCase();
    if (low.length !== text.length) return null;
    var spans = [];
    var pos = 0;
    while (pos < low.length && spans.length < 200) {
      var bestIdx = -1;
      var bestLen = 0;
      for (var i = 0; i < lowerTerms.length; i++) {
        var term = lowerTerms[i];
        var idx = low.indexOf(term, pos);
        if (idx === -1) continue;
        if (bestIdx === -1 || idx < bestIdx || (idx === bestIdx && term.length > bestLen)) {
          bestIdx = idx;
          bestLen = term.length;
        }
      }
      if (bestIdx === -1) break;
      spans.push([bestIdx, bestIdx + bestLen]);
      pos = bestIdx + bestLen;
    }
    return spans;
  }

  function appendHighlightedSpans(parent, text, spans) {
    if (!text) return;
    if (!spans || spans.length === 0) {
      parent.textContent = text;
      return;
    }
    var lastIdx = 0;
    for (var i = 0; i < spans.length && i < 200; i++) {
      var pair = spans[i];
      if (!pair || pair.length !== 2) continue;
      var start = pair[0];
      var end = pair[1];
      if (start < lastIdx || end <= start || end > text.length) continue;
      if (start > lastIdx) {
        parent.appendChild(document.createTextNode(text.slice(lastIdx, start)));
      }
      var mark = document.createElement('mark');
      mark.className = 'meninx-search-mark';
      mark.textContent = text.slice(start, end);
      parent.appendChild(mark);
      lastIdx = end;
    }
    if (lastIdx < text.length) {
      parent.appendChild(document.createTextNode(text.slice(lastIdx)));
    }
  }

  function renderSearchResults(items, rawQuery, isRegex) {
    if (!resultsEl) return;
    resultsEl.textContent = '';
    selectedIdx = -1;
    if (!items || items.length === 0) {
      var empty = document.createElement('div');
      empty.className = 'meninx-doc-meta';
      empty.textContent = 'No matches.';
      resultsEl.appendChild(empty);
      return;
    }
    var literalTerms = isRegex ? null : extractLiteralTerms(rawQuery);
    items.forEach(function (item) {
      var a = document.createElement('a');
      a.className = 'meninx-search-item';
      a.href = item.url || '/';

      var head = document.createElement('div');
      head.className = 'meninx-doc-row-head';

      var title = document.createElement('strong');
      title.textContent = item.title || item.file;
      head.appendChild(title);

      var badge = document.createElement('span');
      badge.className = 'meninx-badge';
      badge.textContent = item.collection + (item.date ? ' · ' + item.date : '');
      head.appendChild(badge);
      a.appendChild(head);

      if (item.snippet) {
        var snip = document.createElement('div');
        snip.className = 'meninx-search-snippet';
        var spans = isRegex ? item.highlights : findLiteralSpans(item.snippet, literalTerms);
        appendHighlightedSpans(snip, item.snippet, spans);
        a.appendChild(snip);
      }
      resultsEl.appendChild(a);
    });
  }

  function runSearchQuery() {
    if (!input || !resultsEl) return;
    var q = input.value.trim();
    if (!q) {
      resultsEl.textContent = '';
      return;
    }
    var isRegex = !!(regexChk && regexChk.checked);
    var params = new URLSearchParams();
    params.set('q', q);
    params.set('limit', '30');
    if (scopeChk && scopeChk.checked && scopeChk.value) params.set('c', scopeChk.value);
    if (entriesChk && entriesChk.checked) params.set('entries', '1');
    if (isRegex) params.set('regex', '1');

    fetch('/api/search?' + params.toString())
      .then(function (r) { return r.json(); })
      .then(function (data) {
        if (data.error) {
          resultsEl.textContent = data.error;
          return;
        }
        renderSearchResults(data.results || [], q, isRegex);
      })
      .catch(function () {});
  }

  if (input) {
    input.addEventListener('input', function () {
      clearTimeout(debounceTimer);
      debounceTimer = setTimeout(runSearchQuery, 120);
    });
    input.addEventListener('keydown', function (e) {
      if (!resultsEl) return;
      var items = resultsEl.querySelectorAll('.meninx-search-item');
      if (e.key === 'ArrowDown' && items.length > 0) {
        e.preventDefault();
        selectedIdx = (selectedIdx + 1) % items.length;
        items.forEach(function (el, idx) { el.classList.toggle('is-selected', idx === selectedIdx); });
        items[selectedIdx].scrollIntoView({ block: 'nearest' });
      } else if (e.key === 'ArrowUp' && items.length > 0) {
        e.preventDefault();
        selectedIdx = (selectedIdx - 1 + items.length) % items.length;
        items.forEach(function (el, idx) { el.classList.toggle('is-selected', idx === selectedIdx); });
        items[selectedIdx].scrollIntoView({ block: 'nearest' });
      } else if (e.key === 'Enter' && selectedIdx >= 0 && items[selectedIdx]) {
        e.preventDefault();
        window.location.assign(items[selectedIdx].getAttribute('href'));
      }
    });
  }
  if (scopeChk) scopeChk.addEventListener('change', runSearchQuery);
  if (entriesChk) entriesChk.addEventListener('change', runSearchQuery);
  if (regexChk) regexChk.addEventListener('change', runSearchQuery);

  // 5. Reader Scroll-Spy TOC (with collapsible subsection expansion for long docs).
  var tocLinks = Array.prototype.slice.call(document.querySelectorAll('.meninx-toc-link'));
  if (tocLinks.length > 0) {
    var tocTopItems = Array.prototype.slice.call(document.querySelectorAll('.meninx-toc-list > li'));
    var headings = [];
    tocLinks.forEach(function (a) {
      var rawHref = a.getAttribute('href') || '';
      if (rawHref.charAt(0) !== '#') return;
      var id = decodeURIComponent(rawHref.slice(1));
      var el = document.getElementById(id);
      if (el) headings.push({ el: el, link: a });
    });

    if (headings.length > 0) {
      var updateToc = function () {
        var offset = 120;
        var current = headings[0];
        for (var i = 0; i < headings.length; i++) {
          if (headings[i].el.getBoundingClientRect().top <= offset) {
            current = headings[i];
          } else {
            break;
          }
        }
        tocLinks.forEach(function (a) { a.classList.remove('is-active'); });
        tocTopItems.forEach(function (li) { li.classList.remove('is-expanded'); });
        if (current) {
          current.link.classList.add('is-active');
          var topLi = current.link.closest('.meninx-toc-list > li');
          if (topLi) topLi.classList.add('is-expanded');
        }
      };

      var ticking = false;
      window.addEventListener('scroll', function () {
        if (!ticking) {
          window.requestAnimationFrame(function () {
            updateToc();
            ticking = false;
          });
          ticking = true;
        }
      }, { passive: true });
      window.addEventListener('hashchange', updateToc);
      updateToc();
    }
  }

  // 5b. Copy buttons on code blocks (.highlight and .article-body pre:not(.mermaid)).
  function attachCopyButton(targetEl) {
    if (!targetEl || !targetEl.parentNode || targetEl.closest('.code-block-wrap')) return;
    var wrap = document.createElement('div');
    wrap.className = 'code-block-wrap';
    targetEl.parentNode.insertBefore(wrap, targetEl);
    wrap.appendChild(targetEl);

    var btn = document.createElement('button');
    btn.className = 'code-copy-btn';
    btn.type = 'button';
    btn.setAttribute('aria-label', 'Copy code');
    btn.textContent = 'Copy';

    var resetTimer = null;
    btn.addEventListener('click', function () {
      var code = targetEl.querySelector('code');
      var text = code ? code.textContent : targetEl.textContent;
      if (!navigator.clipboard || typeof navigator.clipboard.writeText !== 'function') return;
      navigator.clipboard.writeText(text || '').then(function () {
        btn.classList.add('is-copied');
        btn.textContent = 'Copied';
        clearTimeout(resetTimer);
        resetTimer = setTimeout(function () {
          btn.classList.remove('is-copied');
          btn.textContent = 'Copy';
        }, 1800);
      }).catch(function () {});
    });
    wrap.appendChild(btn);
  }

  document.querySelectorAll('.article-body .highlight').forEach(attachCopyButton);
  document.querySelectorAll('.article-body pre:not(.mermaid)').forEach(function (pre) {
    if (pre.closest('.highlight')) return;
    attachCopyButton(pre);
  });

  // 5c. Wrap Markdown tables in a scrollable container to prevent narrow-pane overflow.
  document.querySelectorAll('.article-body table').forEach(function (tbl) {
    if (!tbl.parentNode || tbl.closest('.table-wrap') || tbl.closest('.highlight') || tbl.closest('.chroma')) return;
    var wrap = document.createElement('div');
    wrap.className = 'table-wrap';
    wrap.setAttribute('tabindex', '0');
    tbl.parentNode.insertBefore(wrap, tbl);
    wrap.appendChild(tbl);
  });

  // 6. Client-side KaTeX math rendering (strictly $$, \[...\], \(...\) — single $ disabled).
  var articleEls = document.querySelectorAll('.article-body');
  if (articleEls.length > 0 && typeof window.renderMathInElement === 'function') {
    var katexOpts = {
      delimiters: [
        { left: '$$', right: '$$', display: true },
        { left: '\\[', right: '\\]', display: true },
        { left: '\\(', right: '\\)', display: false }
      ],
      throwOnError: false
    };
    articleEls.forEach(function (el) {
      try {
        window.renderMathInElement(el, katexOpts);
      } catch (_) {}
    });
  }

  // 7. Client-side Mermaid rendering from vendored offline bundle.
  function readMermaidConfig(isDark) {
    var rootStyle = window.getComputedStyle(htmlEl);
    var cssVar = function (name) {
      return rootStyle.getPropertyValue(name).trim();
    };
    var font = cssVar('--mermaid-font-family');
    var explicitTheme = cssVar('--mermaid-theme');
    var bg = cssVar('--mermaid-bg');
    var primary = cssVar('--mermaid-primary-color');
    var primaryText = cssVar('--mermaid-primary-text');
    var primaryBorder = cssVar('--mermaid-primary-border');
    var secondary = cssVar('--mermaid-secondary-color');
    var tertiary = cssVar('--mermaid-tertiary-color');
    var line = cssVar('--mermaid-line-color');
    var text = cssVar('--mermaid-text-color');
    var clusterBg = cssVar('--mermaid-cluster-bg');
    var clusterBorder = cssVar('--mermaid-cluster-border');
    var noteBg = cssVar('--mermaid-note-bg');
    var noteText = cssVar('--mermaid-note-text');
    var noteBorder = cssVar('--mermaid-note-border');

    var hasPalette = Boolean(bg || primary || primaryBorder || line);
    var theme = explicitTheme || (hasPalette ? 'base' : (isDark ? 'dark' : (font ? 'neutral' : 'default')));
    var vars = {};
    if (font) vars.fontFamily = font;
    if (hasPalette) {
      vars.darkMode = isDark;
      if (bg) { vars.background = bg; vars.edgeLabelBackground = bg; }
      if (primary) { vars.primaryColor = primary; vars.mainBkg = primary; vars.actorBkg = primary; }
      if (primaryText) { vars.primaryTextColor = primaryText; vars.actorTextColor = primaryText; }
      if (primaryBorder) { vars.primaryBorderColor = primaryBorder; vars.nodeBorder = primaryBorder; vars.actorBorder = primaryBorder; }
      if (secondary) vars.secondaryColor = secondary;
      if (tertiary) vars.tertiaryColor = tertiary;
      if (line) { vars.lineColor = line; vars.signalColor = line; }
      if (text) { vars.textColor = text; vars.signalTextColor = text; }
      if (clusterBg) vars.clusterBkg = clusterBg;
      if (clusterBorder) vars.clusterBorder = clusterBorder;
      if (noteBg) vars.noteBkgColor = noteBg;
      if (noteText) vars.noteTextColor = noteText;
      if (noteBorder) vars.noteBorderColor = noteBorder;
    }

    var cfg = {
      startOnLoad: false,
      theme: theme,
      securityLevel: 'strict'
    };
    if (Object.keys(vars).length) {
      cfg.themeVariables = vars;
    }
    return cfg;
  }

  function renderMermaidDiagrams() {
    var blocks = document.querySelectorAll('pre.mermaid');
    if (!blocks.length || !window.mermaid) return;
    blocks.forEach(function (el) {
      if (!el.dataset.rawSource) {
        el.dataset.rawSource = el.textContent;
      } else {
        el.removeAttribute('data-processed');
        el.textContent = el.dataset.rawSource;
      }
    });
    var isDark = htmlEl.getAttribute('data-theme') === 'dark';
    try {
      window.mermaid.initialize(readMermaidConfig(isDark));
      window.mermaid.run({ nodes: blocks });
    } catch (_) {}
  }
  renderMermaidDiagrams();

  // 8. Explorer date-range filter inputs (navigates via GET query params under strict CSP).
  var dateFilterEl = document.querySelector('.meninx-date-filter');
  if (dateFilterEl) {
    var sinceInput = document.getElementById('meninx-filter-since');
    var untilInput = document.getElementById('meninx-filter-until');
    var applyDateFilter = function () {
      var url = new URL(window.location.href);
      var sinceVal = sinceInput ? sinceInput.value.trim() : '';
      var untilVal = untilInput ? untilInput.value.trim() : '';
      if (sinceVal) {
        url.searchParams.set('since', sinceVal);
      } else {
        url.searchParams.delete('since');
      }
      if (untilVal) {
        url.searchParams.set('until', untilVal);
      } else {
        url.searchParams.delete('until');
      }
      if ((sinceVal || untilVal) && !url.searchParams.get('view')) {
        url.searchParams.set('view', 'entries');
      }
      var qs = url.searchParams.toString();
      window.location.assign(url.pathname + (qs ? '?' + qs : ''));
    };
    if (sinceInput) sinceInput.addEventListener('change', applyDateFilter);
    if (untilInput) untilInput.addEventListener('change', applyDateFilter);
  }
})();
