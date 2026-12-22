(function () {
  'use strict';

  var STORAGE_KEY = 'meninx-site-theme';
  var htmlEl = document.documentElement;

  // 1. Theme toggle synced with html[data-theme="light"|"dark"] and prefers-color-scheme.
  var toggleBtn = document.querySelector('.theme-toggle');
  function syncThemeButton() {
    if (!toggleBtn) return;
    var isDark = htmlEl.getAttribute('data-theme') === 'dark';
    toggleBtn.setAttribute('aria-pressed', isDark ? 'true' : 'false');
    toggleBtn.textContent = isDark ? 'Light' : 'Dark';
  }
  syncThemeButton();

  if (toggleBtn) {
    toggleBtn.addEventListener('click', function () {
      var next = htmlEl.getAttribute('data-theme') === 'dark' ? 'light' : 'dark';
      htmlEl.setAttribute('data-theme', next);
      try { localStorage.setItem(STORAGE_KEY, next); } catch (_) {}
      syncThemeButton();
      renderMermaidDiagrams();
    });
  }

  if (window.matchMedia) {
    var darkMedia = window.matchMedia('(prefers-color-scheme: dark)');
    var onOSChange = function (e) {
      var stored = null;
      try { stored = localStorage.getItem(STORAGE_KEY); } catch (_) {}
      if (stored === 'dark' || stored === 'light') return;
      htmlEl.setAttribute('data-theme', e.matches ? 'dark' : 'light');
      syncThemeButton();
      renderMermaidDiagrams();
    };
    if (typeof darkMedia.addEventListener === 'function') {
      darkMedia.addEventListener('change', onOSChange);
    }
  }

  // 1b. Collapsible mobile header menu (toggled on small screens).
  var siteHeader = document.querySelector('.site-header');
  var menuBtn = document.querySelector('.menu-toggle');
  if (siteHeader && menuBtn) {
    var setMenuOpen = function (open) {
      siteHeader.classList.toggle('is-menu-open', open);
      menuBtn.setAttribute('aria-expanded', open ? 'true' : 'false');
    };
    menuBtn.addEventListener('click', function () {
      setMenuOpen(!siteHeader.classList.contains('is-menu-open'));
    });
    document.addEventListener('keydown', function (e) {
      if (e.key === 'Escape' && siteHeader.classList.contains('is-menu-open')) {
        setMenuOpen(false);
        menuBtn.focus();
      }
    });
    document.addEventListener('click', function (e) {
      if (siteHeader.classList.contains('is-menu-open') && !siteHeader.contains(e.target)) {
        setMenuOpen(false);
      }
    });
    siteHeader.querySelectorAll('.site-nav .nav-link').forEach(function (link) {
      link.addEventListener('click', function () {
        setMenuOpen(false);
      });
    });
  }

  // 2. Copy buttons on both .highlight containers and .article-body pre:not(.mermaid).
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

  var highlightBlocks = document.querySelectorAll('.article-body .highlight');
  highlightBlocks.forEach(attachCopyButton);
  var rawPreBlocks = document.querySelectorAll('.article-body pre:not(.mermaid)');
  rawPreBlocks.forEach(function (pre) {
    if (pre.closest('.highlight')) return;
    attachCopyButton(pre);
  });

  // 2b. Wrap Markdown tables in a scrollable container to preserve table semantics on mobile.
  document.querySelectorAll('.article-body table').forEach(function (tbl) {
    if (!tbl.parentNode || tbl.closest('.table-wrap') || tbl.closest('.highlight') || tbl.closest('.chroma')) return;
    var wrap = document.createElement('div');
    wrap.className = 'table-wrap';
    wrap.setAttribute('tabindex', '0');
    tbl.parentNode.insertBefore(wrap, tbl);
    wrap.appendChild(tbl);
  });

  // 3. Desktop TOC scroll-spy (.is-active on link, .is-expanded on parent H2 item).
  var tocLinks = Array.prototype.slice.call(document.querySelectorAll('.article-toc .toc-nav a[href^="#"]'));
  if (tocLinks.length > 0) {
    var tocTopItems = Array.prototype.slice.call(document.querySelectorAll('.article-toc .toc-nav > ul > li'));
    var headings = [];
    tocLinks.forEach(function (a) {
      var rawHref = a.getAttribute('href') || '';
      if (rawHref.charAt(0) !== '#') return;
      var id = decodeURIComponent(rawHref.slice(1));
      var el = document.getElementById(id);
      if (el) headings.push({ el: el, link: a });
    });

    if (headings.length > 0) {
      var updateTOC = function () {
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
          var topLi = current.link.closest('.article-toc .toc-nav > ul > li');
          if (topLi) topLi.classList.add('is-expanded');
        }
      };

      var ticking = false;
      window.addEventListener('scroll', function () {
        if (!ticking) {
          window.requestAnimationFrame(function () {
            updateTOC();
            ticking = false;
          });
          ticking = true;
        }
      }, { passive: true });
      window.addEventListener('hashchange', updateTOC);
      updateTOC();
    }
  }

  // 4. Conditional KaTeX math rendering ($$, \[...\], \(...\) only; single $ disabled).
  if (typeof window.renderMathInElement === 'function') {
    var mathContainers = document.querySelectorAll('.article-body .math.math-display, .article-body .math.math-inline');
    var targetNodes = mathContainers.length > 0 ? mathContainers : document.querySelectorAll('.article-body');
    var katexOpts = {
      delimiters: [
        { left: '$$', right: '$$', display: true },
        { left: '\\[', right: '\\]', display: true },
        { left: '\\(', right: '\\)', display: false }
      ],
      throwOnError: false
    };
    targetNodes.forEach(function (el) {
      try {
        window.renderMathInElement(el, katexOpts);
      } catch (_) {}
    });
  }

  // 5. Conditional Mermaid rendering with --mermaid-* CSS custom property theming.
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
})();
