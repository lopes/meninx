(function () {
  'use strict';

  var canvas = document.getElementById('meninx-graph-canvas');
  if (!canvas) return;

  var rootEl = document.getElementById('meninx-insights-root');
  var toggleOverviewBtn = document.getElementById('meninx-toggle-overview');
  var collectionTabsEl = document.getElementById('meninx-collection-tabs');
  var collectionTabPanelEl = document.getElementById('meninx-collection-tab-panel');
  var kpisEl = document.getElementById('meninx-insights-kpis');
  var colorSelect = document.getElementById('meninx-graph-color');
  var isolatedChk = document.getElementById('meninx-graph-isolated');
  var isolatedLabelEl = document.getElementById('meninx-graph-isolated-label');
  var graphColsEl = document.getElementById('meninx-graph-collections');
  var zoomInBtn = document.getElementById('meninx-graph-zoom-in');
  var zoomOutBtn = document.getElementById('meninx-graph-zoom-out');
  var fitBtn = document.getElementById('meninx-graph-fit');
  var legendEl = document.getElementById('meninx-graph-legend');
  var tooltip = document.getElementById('meninx-graph-tooltip');

  var hubsEl = document.getElementById('meninx-insight-hubs');
  var attentionEl = document.getElementById('meninx-insight-attention');
  var tagsHeadingEl = document.getElementById('meninx-tags-heading');
  var tagsModeEl = document.getElementById('meninx-tags-mode');
  var tagsChartEl = document.getElementById('meninx-chart-tags');
  var linksChartEl = document.getElementById('meninx-chart-links');
  var wordsChartEl = document.getElementById('meninx-chart-words');
  var outliersEl = document.getElementById('meninx-insight-outliers');
  var collectionsCardEl = document.getElementById('meninx-card-collections');
  var collectionsEl = document.getElementById('meninx-insight-collections');
  var activityCardEl = document.getElementById('meninx-card-activity');
  var activityChartEl = document.getElementById('meninx-chart-activity');

  var lightPalette = [
    '#057dbc', '#198038', '#8a3ffc', '#d97706', '#da1e28',
    '#009d9a', '#ee5396', '#4f46e5', '#0284c7', '#65a30d'
  ];
  var darkPalette = [
    '#38bdf8', '#4ade80', '#c084fc', '#fbbf24', '#f87171',
    '#2dd4bf', '#f472b6', '#818cf8', '#60a5fa', '#a3e635'
  ];

  var defaultTooltip = 'Hover to inspect neighbors; click to open; drag canvas to pan or scroll to zoom.';

  var pageMode = (rootEl && rootEl.getAttribute('data-mode')) || 'home';
  var activeCollection = (rootEl && rootEl.getAttribute('data-collection')) || '';
  var baseExplorerPath = (rootEl && rootEl.getAttribute('data-base-path')) || (activeCollection ? '/c/' + encodeURIComponent(activeCollection) : '/all');
  var userChoseColorMode = false;
  var activeTagMode = 'domains';
  var activeCollectionTab = 'hubs';
  var overviewHidden = false;
  var graphNeedsBuild = false;

  var rawGraph = null;
  var rawStats = null;
  var allGraphCollections = [];
  var collectionColorMap = Object.create(null);
  var selectedCollections = Object.create(null);
  var selectedCollectionCount = 0;
  var simNodes = [];
  var simEdges = [];
  var adjMap = Object.create(null);
  var legendEntries = [];
  var hovered = null;
  var draggingNode = null;
  var panning = false;
  var panStart = null;
  var downPos = null;
  var isolatedDividerY = null;
  var isolatedBandCount = 0;

  var view = { scale: 1, tx: 0, ty: 0 };
  var cssWidth = 900;
  var cssHeight = pageMode === 'collection' ? 320 : 520;

  function isDarkTheme() {
    var attr = document.documentElement.getAttribute('data-theme');
    if (attr === 'dark') return true;
    if (attr === 'light') return false;
    return !!(window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches);
  }

  function activePalette() {
    return isDarkTheme() ? darkPalette : lightPalette;
  }

  function isUsableBgColor(c) {
    if (!c) return false;
    var low = c.toLowerCase();
    return low !== 'transparent' &&
      low !== 'rgba(0, 0, 0, 0)' &&
      low !== 'inherit' &&
      low !== 'initial' &&
      low !== 'unset' &&
      low !== 'revert' &&
      low !== 'currentcolor';
  }

  function colorMatchesTheme(c, dark) {
    var m = /^rgba?\(\s*(\d+)\s*,\s*(\d+)\s*,\s*(\d+)/.exec(c);
    if (!m) return true;
    var lum = (0.299 * Number(m[1]) + 0.587 * Number(m[2]) + 0.114 * Number(m[3])) / 255;
    return dark ? lum < 0.5 : lum >= 0.5;
  }

  function pageBgColor(dark) {
    // Prefer --mx-bg custom property: it updates synchronously on data-theme switch
    // even when a BYO stylesheet sets a CSS transition on body background-color.
    var mxBg = getComputedStyle(document.documentElement).getPropertyValue('--mx-bg').trim();
    if (isUsableBgColor(mxBg)) return mxBg;
    var canvasBg = getComputedStyle(canvas).backgroundColor;
    if (isUsableBgColor(canvasBg) && colorMatchesTheme(canvasBg, dark)) return canvasBg;
    var bodyBg = getComputedStyle(document.body).backgroundColor;
    if (isUsableBgColor(bodyBg) && colorMatchesTheme(bodyBg, dark)) return bodyBg;
    return dark ? '#111418' : '#ffffff';
  }

  function explorerBasePath() {
    return baseExplorerPath;
  }

  function explorerFilterURL(params) {
    var qs = new URLSearchParams();
    Object.keys(params).forEach(function (k) {
      if (params[k]) qs.set(k, params[k]);
    });
    var s = qs.toString();
    return explorerBasePath() + (s ? '?' + s : '');
  }

  function truncate(str, max) {
    if (!str || str.length <= max) return str || '';
    return str.slice(0, max - 1) + '…';
  }

  function fmtInt(n) {
    return Number(n || 0).toLocaleString();
  }

  function syncCanvasResolution() {
    cssWidth = Math.max(240, canvas.clientWidth || 900);
    cssHeight = Math.max(240, canvas.clientHeight || 520);
    var dpr = window.devicePixelRatio || 1;
    canvas.width = Math.round(cssWidth * dpr);
    canvas.height = Math.round(cssHeight * dpr);
  }

  function screenToWorld(sx, sy) {
    return {
      x: (sx - view.tx) / view.scale,
      y: (sy - view.ty) / view.scale
    };
  }

  function computeConnectedComponents(nodes, edges) {
    var byId = Object.create(null);
    var adj = Object.create(null);
    nodes.forEach(function (n) {
      byId[n.id] = n;
      adj[n.id] = [];
    });
    edges.forEach(function (e) {
      if (adj[e.s.id] && adj[e.t.id]) {
        adj[e.s.id].push(e.t.id);
        adj[e.t.id].push(e.s.id);
      }
    });

    var visited = Object.create(null);
    var comps = [];
    nodes.forEach(function (n) {
      if (visited[n.id]) return;
      visited[n.id] = true;
      var queue = [n.id];
      var comp = [];
      for (var q = 0; q < queue.length; q++) {
        var cur = queue[q];
        comp.push(byId[cur]);
        var nbrs = adj[cur];
        for (var i = 0; i < nbrs.length; i++) {
          var nxt = nbrs[i];
          if (!visited[nxt]) {
            visited[nxt] = true;
            queue.push(nxt);
          }
        }
      }
      comp.sort(function (a, b) {
        if (b.degree !== a.degree) return b.degree - a.degree;
        return a.id < b.id ? -1 : (a.id > b.id ? 1 : 0);
      });
      comps.push(comp);
    });

    comps.sort(function (a, b) {
      if (b.length !== a.length) return b.length - a.length;
      return a[0].id < b[0].id ? -1 : (a[0].id > b[0].id ? 1 : 0);
    });
    return comps;
  }

  // Deterministic synchronous Fruchterman-Reingold layout for one connected component.
  function layoutComponent(compNodes, compEdges) {
    var n = compNodes.length;
    var k = 54;

    if (n === 1) {
      compNodes[0].x = 0;
      compNodes[0].y = 0;
      return { w: compNodes[0].r * 2 + 16, h: compNodes[0].r * 2 + 16 };
    }
    if (n === 2) {
      compNodes[0].x = -k * 0.65;
      compNodes[0].y = 0;
      compNodes[1].x = k * 0.65;
      compNodes[1].y = 0;
      return {
        w: k * 1.3 + compNodes[0].r + compNodes[1].r + 24,
        h: Math.max(compNodes[0].r, compNodes[1].r) * 2 + 24
      };
    }

    // Golden-angle spiral seed ordered by descending degree puts hubs near center.
    var goldenAngle = 2.399963229728653;
    for (var i = 0; i < n; i++) {
      var rad = k * 0.55 * Math.sqrt(i + 0.5);
      var ang = i * goldenAngle;
      compNodes[i].x = Math.cos(ang) * rad;
      compNodes[i].y = Math.sin(ang) * rad;
    }

    var dxArr = new Float64Array(n);
    var dyArr = new Float64Array(n);
    var idxOf = Object.create(null);
    for (var m = 0; m < n; m++) {
      idxOf[compNodes[m].id] = m;
    }

    var edgePairs = [];
    for (var e = 0; e < compEdges.length; e++) {
      var si = idxOf[compEdges[e].s.id];
      var ti = idxOf[compEdges[e].t.id];
      if (si !== undefined && ti !== undefined && si !== ti) {
        var minDeg = Math.min(compNodes[si].degree, compNodes[ti].degree);
        edgePairs.push({ s: si, t: ti, damp: 1 + 0.08 * minDeg });
      }
    }

    var iters = n > 250 ? 90 : (n > 120 ? 140 : 180);
    var k2 = k * k;

    for (var iter = 0; iter < iters; iter++) {
      var temp = k * 2.2 * Math.pow(1 - iter / iters, 1.35);
      if (temp < 0.2) temp = 0.2;

      for (var z = 0; z < n; z++) {
        dxArr[z] = 0;
        dyArr[z] = 0;
      }

      // Pairwise repulsion within this connected component.
      for (var a = 0; a < n; a++) {
        var ax = compNodes[a].x;
        var ay = compNodes[a].y;
        for (var b = a + 1; b < n; b++) {
          var dx = ax - compNodes[b].x;
          var dy = ay - compNodes[b].y;
          var dist2 = dx * dx + dy * dy + 0.01;
          var dist = Math.sqrt(dist2);
          var rep = k2 / dist;
          var rx = (dx / dist) * rep;
          var ry = (dy / dist) * rep;
          dxArr[a] += rx; dyArr[a] += ry;
          dxArr[b] -= rx; dyArr[b] -= ry;
        }
      }

      // Edge spring attraction.
      for (var ep = 0; ep < edgePairs.length; ep++) {
        var p = edgePairs[ep];
        var edx = compNodes[p.s].x - compNodes[p.t].x;
        var edy = compNodes[p.s].y - compNodes[p.t].y;
        var edist = Math.sqrt(edx * edx + edy * edy) || 0.01;
        var att = (edist * edist) / (k * p.damp);
        var px = (edx / edist) * att;
        var py = (edy / edist) * att;
        dxArr[p.s] -= px; dyArr[p.s] -= py;
        dxArr[p.t] += px; dyArr[p.t] += py;
      }

      // Slightly stronger vertical gravity gently spreads components along the wide canvas aspect.
      for (var g = 0; g < n; g++) {
        dxArr[g] -= compNodes[g].x * 0.055;
        dyArr[g] -= compNodes[g].y * 0.11;
      }

      // Apply temperature-clamped displacements.
      for (var u = 0; u < n; u++) {
        var disp = Math.sqrt(dxArr[u] * dxArr[u] + dyArr[u] * dyArr[u]);
        if (disp > 0) {
          var stepLen = Math.min(disp, temp);
          compNodes[u].x += (dxArr[u] / disp) * stepLen;
          compNodes[u].y += (dyArr[u] / disp) * stepLen;
        }
      }
    }

    // Overlap-resolution passes so no two circles physically collide.
    for (var pass = 0; pass < 10; pass++) {
      var movedAny = false;
      for (var c1 = 0; c1 < n; c1++) {
        for (var c2 = c1 + 1; c2 < n; c2++) {
          var na = compNodes[c1];
          var nb = compNodes[c2];
          var odx = nb.x - na.x;
          var ody = nb.y - na.y;
          var odist = Math.sqrt(odx * odx + ody * ody) || 0.01;
          var minD = na.r + nb.r + 12;
          if (odist < minD) {
            var push = (minD - odist) * 0.52;
            var ux = (odx / odist) * push;
            var uy = (ody / odist) * push;
            na.x -= ux; na.y -= uy;
            nb.x += ux; nb.y += uy;
            movedAny = true;
          }
        }
      }
      if (!movedAny) break;
    }

    // Center component bounding box on (0, 0).
    var minX = Infinity, maxX = -Infinity, minY = Infinity, maxY = -Infinity;
    for (var kIdx = 0; kIdx < n; kIdx++) {
      var nd = compNodes[kIdx];
      if (nd.x - nd.r < minX) minX = nd.x - nd.r;
      if (nd.x + nd.r > maxX) maxX = nd.x + nd.r;
      if (nd.y - nd.r < minY) minY = nd.y - nd.r;
      if (nd.y + nd.r > maxY) maxY = nd.y + nd.r;
    }
    var midX = (minX + maxX) / 2;
    var midY = (minY + maxY) / 2;
    for (var sIdx = 0; sIdx < n; sIdx++) {
      compNodes[sIdx].x -= midX;
      compNodes[sIdx].y -= midY;
    }
    return { w: (maxX - minX) + 24, h: (maxY - minY) + 24 };
  }

  function packAllComponents(nodes, edges) {
    isolatedDividerY = null;
    isolatedBandCount = 0;
    if (nodes.length === 0) return;

    var comps = computeConnectedComponents(nodes, edges);
    var multi = [];
    var isolated = [];
    comps.forEach(function (c) {
      if (c.length >= 2) multi.push(c);
      else isolated.push(c[0]);
    });

    // Edge index per component for fast local lookup.
    var compIdOf = Object.create(null);
    multi.forEach(function (c, idx) {
      c.forEach(function (n) { compIdOf[n.id] = idx; });
    });
    var compEdges = multi.map(function () { return []; });
    edges.forEach(function (e) {
      var ci = compIdOf[e.s.id];
      if (ci !== undefined && ci === compIdOf[e.t.id]) {
        compEdges[ci].push(e);
      }
    });

    // Lay out each connected component independently.
    var boxes = multi.map(function (c, idx) {
      var dim = layoutComponent(c, compEdges[idx]);
      return { nodes: c, w: dim.w, h: dim.h };
    });

    // Pack connected component boxes in a balanced 2D shelf layout.
    var totalArea = 0;
    var maxBoxW = 0;
    boxes.forEach(function (b) {
      totalArea += (b.w + 40) * (b.h + 40);
      if (b.w > maxBoxW) maxBoxW = b.w;
    });
    var aspect = Math.max(1.2, cssWidth / Math.max(1, cssHeight));
    var shelfWidth = Math.max(maxBoxW, Math.sqrt(totalArea * aspect) * 1.05);

    var gap = 42;
    var curX = 0;
    var curY = 0;
    var rowH = 0;
    var maxUsedX = 0;
    var maxUsedY = 0;

    boxes.forEach(function (b) {
      if (curX > 0 && curX + b.w > shelfWidth) {
        curX = 0;
        curY += rowH + gap;
        rowH = 0;
      }
      var cx = curX + b.w / 2;
      var cy = curY + b.h / 2;
      b.nodes.forEach(function (n) {
        n.x += cx;
        n.y += cy;
      });
      curX += b.w + gap;
      if (b.h > rowH) rowH = b.h;
      if (curX - gap > maxUsedX) maxUsedX = curX - gap;
      if (curY + b.h > maxUsedY) maxUsedY = curY + b.h;
    });

    // Place isolated nodes cleanly in a bottom band so they never distort connected clusters.
    if (isolated.length > 0) {
      isolated.sort(function (a, b) {
        if (a.colorIdx !== b.colorIdx) return a.colorIdx - b.colorIdx;
        return a.id < b.id ? -1 : (a.id > b.id ? 1 : 0);
      });
      var cell = 28;
      var targetCols = Math.max(6, Math.min(isolated.length, Math.round(Math.max(maxUsedX, 420) / cell)));
      var bandW = (targetCols - 1) * cell;
      var startX = maxUsedX > 0 ? Math.max(0, (maxUsedX - bandW) / 2) : 0;
      var startY = boxes.length > 0 ? maxUsedY + 52 : 0;
      if (boxes.length > 0) {
        isolatedDividerY = maxUsedY + 26;
        isolatedBandCount = isolated.length;
      }
      isolated.forEach(function (n, i) {
        var col = i % targetCols;
        var row = Math.floor(i / targetCols);
        n.x = startX + col * cell;
        n.y = startY + row * cell;
      });
    }
  }

  function fitToViewport() {
    if (simNodes.length === 0) {
      view.scale = 1;
      view.tx = cssWidth / 2;
      view.ty = cssHeight / 2;
      return;
    }
    var minX = Infinity, maxX = -Infinity, minY = Infinity, maxY = -Infinity;
    simNodes.forEach(function (n) {
      if (n.x - n.r < minX) minX = n.x - n.r;
      if (n.x + n.r > maxX) maxX = n.x + n.r;
      if (n.y - n.r < minY) minY = n.y - n.r;
      if (n.y + n.r > maxY) maxY = n.y + n.r;
    });
    var pad = 42;
    var spanW = Math.max(40, maxX - minX);
    var spanH = Math.max(40, maxY - minY);
    var availW = Math.max(80, cssWidth - pad * 2);
    var availH = Math.max(80, cssHeight - pad * 2);
    var s = Math.min(availW / spanW, availH / spanH);
    s = Math.max(0.2, Math.min(1.6, s));
    view.scale = s;
    view.tx = cssWidth / 2 - ((minX + maxX) / 2) * s;
    view.ty = cssHeight / 2 - ((minY + maxY) / 2) * s;
  }

  function renderLegend() {
    if (!legendEl) return;
    legendEl.textContent = '';
    if (!legendEntries.length) {
      legendEl.style.display = 'none';
      return;
    }
    legendEl.style.display = '';
    var palette = activePalette();
    legendEntries.forEach(function (entry) {
      var item = document.createElement('span');
      item.className = 'meninx-legend-item';
      var dot = document.createElement('span');
      dot.className = 'meninx-legend-dot';
      dot.style.backgroundColor = palette[entry.colorIdx];
      var lbl = document.createElement('span');
      lbl.textContent = entry.label;
      var cnt = document.createElement('span');
      cnt.className = 'meninx-count';
      cnt.textContent = String(entry.count);
      item.appendChild(dot);
      item.appendChild(lbl);
      item.appendChild(cnt);
      legendEl.appendChild(item);
    });
  }

  function drawLabelPill(ctx, text, sx, sy, dark, bgCol, fgCol, bold) {
    ctx.font = (bold ? '600 ' : '') + '11.5px system-ui, -apple-system, sans-serif';
    var metrics = ctx.measureText(text);
    var tw = metrics.width;
    var ph = 18;
    var pw = tw + 10;
    var bx = sx;
    var by = sy - ph / 2;
    if (bx + pw > cssWidth - 6) {
      bx = Math.max(6, sx - pw - 16);
    }
    ctx.save();
    ctx.fillStyle = bgCol;
    ctx.globalAlpha = 0.88;
    ctx.beginPath();
    if (ctx.roundRect) {
      ctx.roundRect(bx, by, pw, ph, 3);
    } else {
      ctx.rect(bx, by, pw, ph);
    }
    ctx.fill();
    ctx.globalAlpha = 1;
    ctx.strokeStyle = dark ? 'rgba(255,255,255,0.16)' : 'rgba(0,0,0,0.14)';
    ctx.lineWidth = 1;
    ctx.stroke();
    ctx.fillStyle = fgCol;
    ctx.fillText(text, bx + 5, sy + 4);
    ctx.restore();
    return { x1: bx - 3, y1: by - 2, x2: bx + pw + 3, y2: by + ph + 2 };
  }

  function rectsOverlap(a, b) {
    return a.x1 < b.x2 && a.x2 > b.x1 && a.y1 < b.y2 && a.y2 > b.y1;
  }

  function drawArrowhead(ctx, x1, y1, x2, y2, targetRadius) {
    var dx = x2 - x1;
    var dy = y2 - y1;
    var dist = Math.hypot(dx, dy);
    if (dist < targetRadius + 8) return;
    var ux = dx / dist;
    var uy = dy / dist;
    var tipX = x2 - ux * (targetRadius + 2);
    var tipY = y2 - uy * (targetRadius + 2);
    var len = 7;
    var spread = 0.42;
    var ang = Math.atan2(uy, ux);
    ctx.beginPath();
    ctx.moveTo(tipX, tipY);
    ctx.lineTo(tipX - len * Math.cos(ang - spread), tipY - len * Math.sin(ang - spread));
    ctx.lineTo(tipX - len * Math.cos(ang + spread), tipY - len * Math.sin(ang + spread));
    ctx.closePath();
    ctx.fill();
  }

  function draw() {
    var ctx = canvas.getContext('2d');
    var dpr = window.devicePixelRatio || 1;
    var dark = isDarkTheme();
    var palette = activePalette();
    var bgCol = pageBgColor(dark);
    var fgCol = dark ? '#e6edf3' : '#1f2328';

    ctx.save();
    ctx.scale(dpr, dpr);
    ctx.clearRect(0, 0, cssWidth, cssHeight);

    if (simNodes.length === 0) {
      ctx.font = '13px system-ui, -apple-system, sans-serif';
      ctx.fillStyle = dark ? 'rgba(230,237,243,0.65)' : 'rgba(31,35,40,0.62)';
      ctx.textAlign = 'center';
      ctx.fillText('No connected documents in this scope. Check "Show isolated" to display unlinked docs.', cssWidth / 2, cssHeight / 2);
      ctx.restore();
      return;
    }

    var focusSet = null;
    if (hovered) {
      focusSet = Object.create(null);
      focusSet[hovered.id] = true;
      var hNbrs = adjMap[hovered.id] || [];
      for (var hi = 0; hi < hNbrs.length; hi++) {
        focusSet[hNbrs[hi]] = true;
      }
    }

    // Subtle separator line above isolated band when both connected & isolated nodes are shown.
    if (isolatedDividerY !== null) {
      var divScreenY = isolatedDividerY * view.scale + view.ty;
      if (divScreenY > 12 && divScreenY < cssHeight - 12) {
        ctx.save();
        ctx.strokeStyle = dark ? 'rgba(255,255,255,0.14)' : 'rgba(0,0,0,0.14)';
        ctx.setLineDash([4, 4]);
        ctx.lineWidth = 1;
        ctx.beginPath();
        ctx.moveTo(16, divScreenY);
        ctx.lineTo(cssWidth - 16, divScreenY);
        ctx.stroke();
        ctx.setLineDash([]);
        ctx.font = '10.5px system-ui, -apple-system, sans-serif';
        ctx.fillStyle = dark ? 'rgba(230,237,243,0.5)' : 'rgba(31,35,40,0.5)';
        ctx.fillText('Isolated (' + isolatedBandCount + ')', 18, divScreenY + 13);
        ctx.restore();
      }
    }

    // Draw edges.
    for (var ei = 0; ei < simEdges.length; ei++) {
      var edge = simEdges[ei];
      var sx = edge.s.x * view.scale + view.tx;
      var sy = edge.s.y * view.scale + view.ty;
      var tx = edge.t.x * view.scale + view.tx;
      var ty = edge.t.y * view.scale + view.ty;
      var isFocusedEdge = hovered && (edge.s === hovered || edge.t === hovered);

      ctx.beginPath();
      ctx.moveTo(sx, sy);
      ctx.lineTo(tx, ty);
      if (hovered) {
        if (isFocusedEdge) {
          ctx.strokeStyle = dark ? 'rgba(230,237,243,0.72)' : 'rgba(15,23,42,0.65)';
          ctx.lineWidth = 1.6;
        } else {
          ctx.strokeStyle = dark ? 'rgba(255,255,255,0.05)' : 'rgba(0,0,0,0.05)';
          ctx.lineWidth = 1;
        }
      } else {
        ctx.strokeStyle = dark ? 'rgba(255,255,255,0.18)' : 'rgba(15,23,42,0.16)';
        ctx.lineWidth = 1;
      }
      ctx.stroke();

      if (isFocusedEdge) {
        ctx.fillStyle = dark ? 'rgba(230,237,243,0.82)' : 'rgba(15,23,42,0.75)';
        var tr = Math.max(3, edge.t.r * Math.min(1.25, Math.max(0.7, view.scale)));
        drawArrowhead(ctx, sx, sy, tx, ty, tr);
      }
    }

    // Draw nodes.
    var nodeRadiusScale = Math.min(1.25, Math.max(0.7, view.scale));
    for (var ni = 0; ni < simNodes.length; ni++) {
      var n = simNodes[ni];
      var nx = n.x * view.scale + view.tx;
      var ny = n.y * view.scale + view.ty;
      var nr = Math.max(3, n.r * nodeRadiusScale);
      var dimmed = focusSet && !focusSet[n.id];

      ctx.save();
      ctx.globalAlpha = dimmed ? 0.16 : 0.95;
      ctx.beginPath();
      ctx.arc(nx, ny, nr, 0, Math.PI * 2);
      ctx.fillStyle = palette[n.colorIdx];
      ctx.fill();

      ctx.lineWidth = n === hovered ? 2.2 : 1;
      ctx.strokeStyle = n === hovered
        ? (dark ? '#ffffff' : '#0f172a')
        : (dark ? 'rgba(17,20,24,0.85)' : 'rgba(255,255,255,0.85)');
      ctx.stroke();
      ctx.restore();
    }

    // Draw crisp non-overlapping labels.
    var placedBoxes = [];
    if (hovered) {
      var hnx = hovered.x * view.scale + view.tx;
      var hny = hovered.y * view.scale + view.ty;
      var hnr = Math.max(3, hovered.r * nodeRadiusScale);
      placedBoxes.push(drawLabelPill(ctx, truncate(hovered.title, 44), hnx + hnr + 6, hny, dark, bgCol, fgCol, true));

      var nbrIds = adjMap[hovered.id] || [];
      var shownNbrs = 0;
      for (var k = 0; k < simNodes.length && shownNbrs < 10; k++) {
        var cn = simNodes[k];
        if (cn === hovered || nbrIds.indexOf(cn.id) === -1) continue;
        var cnx = cn.x * view.scale + view.tx;
        var cny = cn.y * view.scale + view.ty;
        var cnr = Math.max(3, cn.r * nodeRadiusScale);
        var cand = { x1: cnx + cnr + 4, y1: cny - 10, x2: cnx + cnr + 150, y2: cny + 10 };
        var collides = placedBoxes.some(function (b) { return rectsOverlap(b, cand); });
        if (!collides) {
          placedBoxes.push(drawLabelPill(ctx, truncate(cn.title, 28), cnx + cnr + 5, cny, dark, bgCol, fgCol, false));
          shownNbrs++;
        }
      }
    } else {
      // Top hub labels (sorted descending by degree), strictly collision-checked.
      var hubCandidates = simNodes.filter(function (n) { return n.visDegree >= 2 || simNodes.length <= 16; });
      hubCandidates.sort(function (a, b) {
        if (b.degree !== a.degree) return b.degree - a.degree;
        return a.id < b.id ? -1 : 1;
      });
      var labelLimit = Math.min(10, hubCandidates.length);
      var placed = 0;
      for (var hi2 = 0; hi2 < hubCandidates.length && placed < labelLimit; hi2++) {
        var hn = hubCandidates[hi2];
        var lx = hn.x * view.scale + view.tx;
        var ly = hn.y * view.scale + view.ty;
        var lr = Math.max(3, hn.r * nodeRadiusScale);
        if (lx < 10 || lx > cssWidth - 40 || ly < 14 || ly > cssHeight - 14) continue;
        var labelText = truncate(hn.title, 26);
        ctx.font = '11.5px system-ui, -apple-system, sans-serif';
        var lw = ctx.measureText(labelText).width + 12;
        var box = { x1: lx + lr + 3, y1: ly - 10, x2: lx + lr + 3 + lw, y2: ly + 10 };
        if (placedBoxes.some(function (b) { return rectsOverlap(b, box); })) continue;
        placedBoxes.push(drawLabelPill(ctx, labelText, lx + lr + 5, ly, dark, bgCol, fgCol, false));
        placed++;
      }
    }

    ctx.restore();
  }

  function initGraphCollections() {
    allGraphCollections = [];
    collectionColorMap = Object.create(null);
    selectedCollections = Object.create(null);
    selectedCollectionCount = 0;
    if (!rawGraph || !rawGraph.nodes) return;

    var counts = Object.create(null);
    rawGraph.nodes.forEach(function (n) {
      counts[n.collection] = (counts[n.collection] || 0) + 1;
    });
    var names = Object.keys(counts).sort(function (a, b) {
      if (counts[b] !== counts[a]) return counts[b] - counts[a];
      return a < b ? -1 : (a > b ? 1 : 0);
    });
    names.forEach(function (name, i) {
      var ci = i % lightPalette.length;
      collectionColorMap[name] = ci;
      allGraphCollections.push({ name: name, total: counts[name], colorIdx: ci });
    });
  }

  function renderGraphCollectionFilter() {
    if (!graphColsEl) return;
    graphColsEl.textContent = '';
    if (allGraphCollections.length < 2) {
      graphColsEl.style.display = 'none';
      return;
    }
    graphColsEl.style.display = '';

    var colorMode = colorSelect ? colorSelect.value : 'collection';
    var showDots = colorMode === 'collection';
    var palette = activePalette();

    var allBtn = document.createElement('button');
    allBtn.type = 'button';
    allBtn.className = 'meninx-chip';
    allBtn.setAttribute('data-graph-col', '');
    if (selectedCollectionCount === 0) allBtn.setAttribute('aria-current', 'true');
    allBtn.textContent = 'All';
    graphColsEl.appendChild(allBtn);

    allGraphCollections.forEach(function (col) {
      var isSelected = !!selectedCollections[col.name];
      var btn = document.createElement('button');
      btn.type = 'button';
      btn.className = 'meninx-chip' + (selectedCollectionCount > 0 && !isSelected ? ' is-dimmed' : '');
      btn.setAttribute('data-graph-col', col.name);
      if (isSelected) btn.setAttribute('aria-current', 'true');

      if (showDots) {
        var dot = document.createElement('span');
        dot.className = 'meninx-legend-dot';
        dot.style.backgroundColor = palette[col.colorIdx];
        btn.appendChild(dot);
      }
      var lbl = document.createElement('span');
      lbl.textContent = col.name;
      var cnt = document.createElement('span');
      cnt.className = 'meninx-count';
      cnt.textContent = String(col.total);
      btn.appendChild(lbl);
      btn.appendChild(cnt);
      graphColsEl.appendChild(btn);
    });
  }

  function rebuildGraph() {
    if (!rawGraph) return;
    syncCanvasResolution();

    var showIsolated = !!(isolatedChk && isolatedChk.checked);
    var candidateNodes = (rawGraph.nodes || []).filter(function (n) {
      if (selectedCollectionCount > 0 && !selectedCollections[n.collection]) return false;
      return true;
    });

    var candIds = Object.create(null);
    candidateNodes.forEach(function (n) { candIds[n.id] = true; });

    var visDeg = Object.create(null);
    var rawVisEdges = [];
    (rawGraph.edges || []).forEach(function (e) {
      if (candIds[e.source] && candIds[e.target]) {
        rawVisEdges.push(e);
        visDeg[e.source] = (visDeg[e.source] || 0) + 1;
        visDeg[e.target] = (visDeg[e.target] || 0) + 1;
      }
    });

    var isolatedCount = 0;
    var filteredNodes = candidateNodes.filter(function (n) {
      if (!visDeg[n.id]) {
        isolatedCount++;
        if (!showIsolated) return false;
      }
      return true;
    });
    if (isolatedLabelEl) {
      isolatedLabelEl.textContent = isolatedCount > 0
        ? 'Show isolated (' + isolatedCount + ')'
        : 'Show isolated';
    }

    var colorMode = colorSelect ? colorSelect.value : (pageMode === 'collection' ? 'domain' : 'collection');
    var colorMap = Object.create(null);
    if (colorMode === 'collection') {
      colorMap = collectionColorMap;
      if (graphColsEl && allGraphCollections.length >= 2) {
        // Collection filter pills already show stable collection color dots; avoid duplicate legend row.
        legendEntries = [];
      } else {
        var colCounts = Object.create(null);
        filteredNodes.forEach(function (n) { colCounts[n.collection] = (colCounts[n.collection] || 0) + 1; });
        legendEntries = Object.keys(colCounts).map(function (k) {
          return { label: k, count: colCounts[k], colorIdx: collectionColorMap[k] || 0 };
        });
      }
    } else {
      var keyCounts = Object.create(null);
      filteredNodes.forEach(function (n) {
        var k = n.domain || 'untagged';
        keyCounts[k] = (keyCounts[k] || 0) + 1;
      });
      var sortedKeys = Object.keys(keyCounts).sort(function (a, b) {
        if (keyCounts[b] !== keyCounts[a]) return keyCounts[b] - keyCounts[a];
        return a < b ? -1 : (a > b ? 1 : 0);
      });
      if (sortedKeys.length === 1 && sortedKeys[0] === 'untagged') {
        colorMap.untagged = 0;
        legendEntries = [];
      } else {
        legendEntries = sortedKeys.map(function (k, i) {
          var ci = i % lightPalette.length;
          colorMap[k] = ci;
          return { label: k, count: keyCounts[k], colorIdx: ci };
        });
      }
    }

    var nodeById = Object.create(null);
    simNodes = filteredNodes.map(function (n) {
      var key = colorMode === 'domain' ? (n.domain || 'untagged') : n.collection;
      var sn = {
        id: n.id,
        title: n.title,
        url: n.url,
        collection: n.collection,
        domain: n.domain || '',
        words: n.words || 0,
        inbound: n.inbound || 0,
        outbound: n.outbound || 0,
        degree: n.degree || 0,
        visDegree: visDeg[n.id] || 0,
        r: Math.min(15, 4.5 + Math.sqrt((n.degree || 0) + 1) * 1.9),
        colorIdx: colorMap[key] !== undefined ? colorMap[key] : 0,
        x: 0,
        y: 0
      };
      nodeById[n.id] = sn;
      return sn;
    });

    simEdges = [];
    adjMap = Object.create(null);
    rawVisEdges.forEach(function (e) {
      var s = nodeById[e.source];
      var t = nodeById[e.target];
      if (s && t) {
        simEdges.push({ s: s, t: t });
        if (!adjMap[s.id]) adjMap[s.id] = [];
        if (!adjMap[t.id]) adjMap[t.id] = [];
        adjMap[s.id].push(t.id);
        adjMap[t.id].push(s.id);
      }
    });

    hovered = null;
    if (tooltip) tooltip.textContent = defaultTooltip;

    packAllComponents(simNodes, simEdges);
    fitToViewport();
    renderGraphCollectionFilter();
    renderLegend();
    draw();
  }

  function hitNode(evt) {
    var rect = canvas.getBoundingClientRect();
    var sx = evt.clientX - rect.left;
    var sy = evt.clientY - rect.top;
    var nodeRadiusScale = Math.min(1.25, Math.max(0.7, view.scale));
    for (var i = simNodes.length - 1; i >= 0; i--) {
      var n = simNodes[i];
      var nx = n.x * view.scale + view.tx;
      var ny = n.y * view.scale + view.ty;
      var nr = Math.max(4, n.r * nodeRadiusScale) + 4;
      var dx = sx - nx;
      var dy = sy - ny;
      if (dx * dx + dy * dy <= nr * nr) return n;
    }
    return null;
  }

  function zoomBy(factor, anchorX, anchorY) {
    var cx = anchorX !== undefined ? anchorX : cssWidth / 2;
    var cy = anchorY !== undefined ? anchorY : cssHeight / 2;
    var nextScale = Math.max(0.15, Math.min(4.0, view.scale * factor));
    var ratio = nextScale / view.scale;
    view.tx = cx - (cx - view.tx) * ratio;
    view.ty = cy - (cy - view.ty) * ratio;
    view.scale = nextScale;
    draw();
  }

  canvas.addEventListener('mousedown', function (e) {
    if (e.button !== 0) return;
    var n = hitNode(e);
    downPos = { x: e.clientX, y: e.clientY };
    if (n) {
      draggingNode = n;
      panning = false;
    } else {
      draggingNode = null;
      panning = true;
      panStart = { x: e.clientX, y: e.clientY, tx: view.tx, ty: view.ty };
    }
  });

  window.addEventListener('mouseup', function (e) {
    if (draggingNode && downPos) {
      var moved = Math.hypot(e.clientX - downPos.x, e.clientY - downPos.y);
      if (moved < 5 && draggingNode.url) {
        window.location.assign(draggingNode.url);
      }
    }
    draggingNode = null;
    panning = false;
    panStart = null;
    downPos = null;
  });

  canvas.addEventListener('mousemove', function (e) {
    var rect = canvas.getBoundingClientRect();
    var sx = e.clientX - rect.left;
    var sy = e.clientY - rect.top;

    if (draggingNode) {
      var wp = screenToWorld(sx, sy);
      draggingNode.x = wp.x;
      draggingNode.y = wp.y;
      draw();
      return;
    }
    if (panning && panStart) {
      view.tx = panStart.tx + (e.clientX - panStart.x);
      view.ty = panStart.ty + (e.clientY - panStart.y);
      draw();
      return;
    }

    var nextHovered = hitNode(e);
    if (nextHovered !== hovered) {
      hovered = nextHovered;
      canvas.style.cursor = hovered ? 'pointer' : 'grab';
      if (tooltip) {
        tooltip.textContent = hovered
          ? hovered.title + ' · ' + hovered.collection + ' · ▼' + hovered.inbound + ' ▲' + hovered.outbound + ' · ' + fmtInt(hovered.words) + 'w'
          : defaultTooltip;
      }
      draw();
    }
  });

  canvas.addEventListener('mouseleave', function () {
    if (hovered && !draggingNode) {
      hovered = null;
      if (tooltip) tooltip.textContent = defaultTooltip;
      draw();
    }
  });

  canvas.addEventListener('wheel', function (e) {
    e.preventDefault();
    var rect = canvas.getBoundingClientRect();
    var sx = e.clientX - rect.left;
    var sy = e.clientY - rect.top;
    zoomBy(e.deltaY < 0 ? 1.16 : 0.86, sx, sy);
  }, { passive: false });

  if (zoomInBtn) zoomInBtn.addEventListener('click', function () { zoomBy(1.25); });
  if (zoomOutBtn) zoomOutBtn.addEventListener('click', function () { zoomBy(0.8); });
  if (fitBtn) fitBtn.addEventListener('click', function () { fitToViewport(); draw(); });

  // Insights renderers.
  function renderKPIs(summary) {
    if (!kpisEl) return;
    kpisEl.textContent = '';
    if (!summary) return;

    var items = [
      { label: 'Docs', value: fmtInt(summary.docs), url: explorerBasePath() },
      { label: 'Connected', value: fmtInt(summary.connected) + ' (' + summary.connected_pct + '%)' },
      {
        label: 'Orphans',
        value: fmtInt(summary.orphans),
        url: explorerFilterURL({ filter: 'orphan' }),
        tone: summary.orphans > 0 ? 'warn' : ''
      },
      { label: 'Edges', value: fmtInt(summary.edges) },
      { label: 'Avg Links', value: String(summary.avg_degree) },
      { label: 'Words', value: fmtInt(summary.total_words) },
      { label: 'Median / Avg', value: fmtInt(summary.median_words) + ' / ' + fmtInt(summary.avg_words) + 'w' }
    ];
    if (summary.queue_items > 0) {
      items.push({
        label: 'Queue',
        value: fmtInt(summary.queue_items),
        url: summary.queue_anchor || explorerFilterURL({ filter: 'queue' })
      });
    }
    if (summary.drafts > 0) {
      items.push({ label: 'Drafts', value: fmtInt(summary.drafts), url: explorerFilterURL({ filter: 'draft' }) });
    }
    if (summary.errors > 0) {
      items.push({ label: 'Errors', value: fmtInt(summary.errors), url: explorerFilterURL({ filter: 'errors' }), tone: 'err' });
    }
    if (summary.warnings > 0) {
      items.push({ label: 'Warnings', value: fmtInt(summary.warnings), url: explorerFilterURL({ filter: 'warnings' }), tone: 'warn' });
    }
    if (summary.markers > 0) {
      items.push({ label: 'Markers', value: fmtInt(summary.markers), url: explorerFilterURL({ filter: 'markers' }) });
    }

    items.forEach(function (it) {
      var el = document.createElement(it.url ? 'a' : 'span');
      el.className = 'meninx-stat-item' + (it.tone ? ' meninx-stat-' + it.tone : '');
      if (it.url) el.href = it.url;
      var lbl = document.createElement('span');
      lbl.className = 'meninx-stat-label';
      lbl.textContent = it.label;
      var val = document.createElement('strong');
      val.textContent = it.value;
      el.appendChild(lbl);
      el.appendChild(val);
      kpisEl.appendChild(el);
    });
  }

  function renderBars(container, rows, linkBuilder) {
    if (!container) return;
    container.textContent = '';
    if (!rows || rows.length === 0) {
      var empty = document.createElement('p');
      empty.className = 'meninx-doc-meta';
      empty.textContent = 'No data available.';
      container.appendChild(empty);
      return;
    }
    var max = rows.reduce(function (m, r) { return Math.max(m, r.count); }, 1);
    rows.forEach(function (r) {
      var row = document.createElement('div');
      row.className = 'meninx-bar-row';

      var labelEl;
      if (linkBuilder) {
        labelEl = document.createElement('a');
        labelEl.href = linkBuilder(r);
      } else {
        labelEl = document.createElement('span');
      }
      labelEl.textContent = r.label;
      labelEl.title = r.label;
      labelEl.style.overflow = 'hidden';
      labelEl.style.textOverflow = 'ellipsis';
      labelEl.style.whiteSpace = 'nowrap';
      row.appendChild(labelEl);

      var track = document.createElement('div');
      track.className = 'meninx-bar-track';
      var fill = document.createElement('div');
      fill.className = 'meninx-bar-fill';
      fill.style.width = (r.count > 0 ? Math.max(2, Math.round((r.count / max) * 100)) : 0) + '%';
      track.appendChild(fill);
      row.appendChild(track);

      var count = document.createElement('span');
      count.className = 'meninx-count';
      count.style.textAlign = 'right';
      count.textContent = String(r.count);
      row.appendChild(count);

      container.appendChild(row);
    });
  }

  function renderDocList(docs, metaFn) {
    var ul = document.createElement('ul');
    ul.className = 'meninx-insight-list';
    docs.forEach(function (d) {
      var li = document.createElement('li');
      li.className = 'meninx-insight-item';
      var a = document.createElement('a');
      a.className = 'meninx-insight-link';
      a.href = d.url;
      a.textContent = d.title;
      a.title = d.file;
      var meta = document.createElement('span');
      meta.className = 'meninx-count';
      meta.style.whiteSpace = 'nowrap';
      meta.textContent = metaFn(d);
      li.appendChild(a);
      li.appendChild(meta);
      ul.appendChild(li);
    });
    return ul;
  }

  function renderHubs(hubs) {
    if (!hubsEl) return;
    hubsEl.textContent = '';
    if (!hubs || hubs.length === 0) {
      var p = document.createElement('p');
      p.className = 'meninx-doc-meta';
      p.textContent = 'No linked documents in this scope yet.';
      hubsEl.appendChild(p);
      return;
    }
    hubsEl.appendChild(renderDocList(hubs.slice(0, 8), function (d) {
      var colPart = activeCollection ? '' : d.collection + ' · ';
      return colPart + d.degree + ' (▼' + d.inbound + ' ▲' + d.outbound + ')';
    }));
  }

  function renderAttention(stats) {
    if (!attentionEl) return;
    attentionEl.textContent = '';
    var sections = 0;

    function addSub(title, total, docs, moreURL, metaFn) {
      if (!docs || docs.length === 0) return;
      sections++;
      var wrap = document.createElement('div');
      wrap.className = 'meninx-insight-sub';
      var head = document.createElement('div');
      head.className = 'meninx-insight-subhead';
      var lbl = document.createElement('span');
      lbl.textContent = title + ' (' + total + ')';
      head.appendChild(lbl);
      if (moreURL && total > docs.length) {
        var more = document.createElement('a');
        more.href = moreURL;
        more.textContent = 'View all';
        head.appendChild(more);
      }
      wrap.appendChild(head);
      wrap.appendChild(renderDocList(docs.slice(0, 5), metaFn));
      attentionEl.appendChild(wrap);
    }

    addSub(
      'Tracked Orphans',
      stats.orphans_total || 0,
      stats.orphans,
      explorerFilterURL({ filter: 'orphan' }),
      function (d) { return (activeCollection ? '' : d.collection + ' · ') + fmtInt(d.words) + 'w'; }
    );
    addSub(
      'Weakly Linked (1 link)',
      stats.weak_links_total || 0,
      stats.weak_links,
      '',
      function (d) { return (activeCollection ? '' : d.collection + ' · ') + '▼' + d.inbound + ' ▲' + d.outbound; }
    );
    addSub(
      'Diagnostics & Markers',
      stats.attention_total || 0,
      stats.attention_docs,
      explorerFilterURL({ filter: 'violations' }),
      function (d) {
        var parts = [];
        if (d.errors) parts.push(d.errors + ' err');
        if (d.warnings) parts.push(d.warnings + ' warn');
        if (d.markers) parts.push(d.markers + ' markers');
        return parts.join(' · ');
      }
    );

    if (sections === 0) {
      var ok = document.createElement('p');
      ok.className = 'meninx-doc-meta';
      ok.textContent = 'All clear — no tracked orphans, weakly-linked docs, or rule issues in this scope.';
      attentionEl.appendChild(ok);
    }
  }

  function renderTagsCard() {
    if (!rawStats || !tagsChartEl) return;
    var hasDomains = rawStats.domains && rawStats.domains.length > 0;
    if (tagsModeEl) {
      tagsModeEl.hidden = !hasDomains;
      var btns = tagsModeEl.querySelectorAll('button[data-tag-mode]');
      btns.forEach(function (b) {
        b.setAttribute('aria-current', b.getAttribute('data-tag-mode') === activeTagMode ? 'true' : 'false');
      });
    }
    var useDomains = hasDomains && activeTagMode === 'domains';
    if (tagsHeadingEl) {
      tagsHeadingEl.textContent = useDomains ? 'Tag Domains' : 'Top Tags (Top 20)';
    }
    var src = useDomains ? rawStats.domains : (rawStats.tags || []).slice(0, 20);
    renderBars(
      tagsChartEl,
      src.map(function (t) { return { label: t.tag, count: t.count }; }),
      function (r) { return explorerFilterURL({ tag: r.label }); }
    );
  }

  function renderOutliers(stats) {
    if (!outliersEl) return;
    outliersEl.textContent = '';
    if (!stats.longest_docs || stats.longest_docs.length === 0) {
      outliersEl.style.display = 'none';
      return;
    }
    outliersEl.style.display = '';

    function makeCol(title, list) {
      var div = document.createElement('div');
      var head = document.createElement('div');
      head.className = 'meninx-insight-subhead';
      head.textContent = title;
      div.appendChild(head);
      div.appendChild(renderDocList(list, function (d) { return fmtInt(d.words) + 'w'; }));
      return div;
    }

    outliersEl.appendChild(makeCol('Longest', stats.longest_docs.slice(0, 3)));
    outliersEl.appendChild(makeCol('Shortest', stats.shortest_docs.slice(0, 3)));
  }

  function renderCollectionsTable(cols) {
    if (!collectionsCardEl || !collectionsEl) return;
    if (!cols || cols.length === 0) {
      collectionsCardEl.style.display = 'none';
      return;
    }
    collectionsCardEl.style.display = '';
    collectionsEl.textContent = '';

    var table = document.createElement('table');
    table.className = 'meninx-mini-table';
    var thead = document.createElement('thead');
    var hr = document.createElement('tr');
    ['Collection', 'Docs', 'Avg Words', 'Avg Links', 'Orphans', 'Issues'].forEach(function (h, i) {
      var th = document.createElement('th');
      if (i > 0) th.className = 'num';
      th.textContent = h;
      hr.appendChild(th);
    });
    thead.appendChild(hr);
    table.appendChild(thead);

    var tbody = document.createElement('tbody');
    cols.forEach(function (c) {
      var tr = document.createElement('tr');
      var tdName = document.createElement('td');
      var a = document.createElement('a');
      a.href = '/c/' + encodeURIComponent(c.name);
      a.textContent = c.name;
      tdName.appendChild(a);
      tr.appendChild(tdName);

      [fmtInt(c.docs), fmtInt(c.avg_words) + 'w', String(c.avg_degree), fmtInt(c.orphans), fmtInt(c.errors + c.warnings)].forEach(function (val) {
        var td = document.createElement('td');
        td.className = 'num';
        td.textContent = val;
        tr.appendChild(td);
      });
      tbody.appendChild(tr);
    });
    table.appendChild(tbody);
    collectionsEl.appendChild(table);
  }

  function renderCollectionTabPanel() {
    if (!collectionTabPanelEl || !rawStats) return;
    collectionTabPanelEl.textContent = '';

    var attCount = (rawStats.orphans_total || 0) + (rawStats.weak_links_total || 0) + (rawStats.attention_total || 0);
    if (collectionTabsEl) {
      var btns = collectionTabsEl.querySelectorAll('button[data-collection-tab]');
      btns.forEach(function (b) {
        var tab = b.getAttribute('data-collection-tab');
        b.setAttribute('aria-current', tab === activeCollectionTab ? 'true' : 'false');
        if (tab === 'attention') {
          b.textContent = attCount > 0 ? 'Attention (' + attCount + ')' : 'Attention';
        }
      });
    }

    if (activeCollectionTab === 'hubs') {
      var hubs = rawStats.top_hubs || [];
      if (hubs.length === 0) {
        var p = document.createElement('p');
        p.className = 'meninx-doc-meta';
        p.textContent = 'No linked documents in this collection yet.';
        collectionTabPanelEl.appendChild(p);
        return;
      }
      collectionTabPanelEl.appendChild(renderDocList(hubs.slice(0, 8), function (d) {
        return d.degree + ' (▼' + d.inbound + ' ▲' + d.outbound + ')';
      }));
      return;
    }

    if (activeCollectionTab === 'attention') {
      var origAtt = attentionEl;
      attentionEl = collectionTabPanelEl;
      renderAttention(rawStats);
      attentionEl = origAtt;
      return;
    }

    if (activeCollectionTab === 'tags') {
      var hasDomains = rawStats.domains && rawStats.domains.length > 0;
      var src = hasDomains ? rawStats.domains : (rawStats.tags || []).slice(0, 14);
      renderBars(
        collectionTabPanelEl,
        src.map(function (t) { return { label: t.tag, count: t.count }; }),
        function (r) { return explorerFilterURL({ tag: r.label }); }
      );
      return;
    }

    if (activeCollectionTab === 'words') {
      var histBox = document.createElement('div');
      renderBars(histBox, (rawStats.word_histogram || []).map(function (b) { return { label: b.bucket, count: b.count }; }));
      collectionTabPanelEl.appendChild(histBox);
      if (rawStats.longest_docs && rawStats.longest_docs.length > 0) {
        var outWrap = document.createElement('div');
        outWrap.className = 'meninx-outliers-grid';
        var origOut = outliersEl;
        outliersEl = outWrap;
        renderOutliers(rawStats);
        outliersEl = origOut;
        collectionTabPanelEl.appendChild(outWrap);
      }
    }
  }

  function renderAllInsights(stats) {
    rawStats = stats;
    if (pageMode === 'collection') {
      renderCollectionTabPanel();
      return;
    }
    renderKPIs(stats.summary);
    renderHubs(stats.top_hubs);
    renderAttention(stats);
    renderTagsCard();
    renderBars(linksChartEl, (stats.link_histogram || []).map(function (b) { return { label: b.bucket, count: b.count }; }));
    renderBars(wordsChartEl, (stats.word_histogram || []).map(function (b) { return { label: b.bucket, count: b.count }; }));
    renderOutliers(stats);
    renderCollectionsTable(stats.collections);

    if (activityChartEl && activityCardEl) {
      var actRows = [];
      if (stats.git_activity && stats.git_activity.length > 0) {
        stats.git_activity.slice(-14).forEach(function (p) {
          actRows.push({ label: p.date + ' (git)', count: p.count });
        });
      }
      if (stats.entry_activity && stats.entry_activity.length > 0) {
        stats.entry_activity.slice(-12).forEach(function (p) {
          actRows.push({ label: p.period + ' (entries)', count: p.count });
        });
      }
      if (actRows.length === 0) {
        activityCardEl.style.display = 'none';
      } else {
        activityCardEl.style.display = '';
        renderBars(activityChartEl, actRows);
      }
    }
  }

  function setOverviewHidden(hidden, persist) {
    overviewHidden = !!hidden;
    if (rootEl && pageMode === 'collection') {
      rootEl.hidden = overviewHidden;
    }
    if (toggleOverviewBtn) {
      toggleOverviewBtn.textContent = overviewHidden ? 'Show overview' : 'Hide overview';
      toggleOverviewBtn.setAttribute('aria-expanded', overviewHidden ? 'false' : 'true');
    }
    if (persist) {
      try { localStorage.setItem('meninx-collection-overview-hidden', overviewHidden ? '1' : '0'); } catch (_) {}
    }
    if (!overviewHidden && rawGraph) {
      if (graphNeedsBuild) {
        graphNeedsBuild = false;
        rebuildGraph();
      } else {
        syncCanvasResolution();
        fitToViewport();
        draw();
      }
    }
  }

  function loadScope() {
    var q = activeCollection ? '?c=' + encodeURIComponent(activeCollection) : '';

    if (!userChoseColorMode && colorSelect) {
      colorSelect.value = activeCollection ? 'domain' : 'collection';
    }
    return Promise.all([
      fetch('/api/graph' + q).then(function (r) { return r.json(); }),
      fetch('/api/stats' + q).then(function (r) { return r.json(); })
    ]).then(function (pair) {
      rawGraph = pair[0];
      initGraphCollections();
      if (overviewHidden) {
        graphNeedsBuild = true;
      } else {
        rebuildGraph();
      }
      renderAllInsights(pair[1]);
    }).catch(function () {});
  }

  if (graphColsEl) {
    graphColsEl.addEventListener('click', function (e) {
      var btn = e.target.closest('button[data-graph-col]');
      if (!btn) return;
      var col = btn.getAttribute('data-graph-col') || '';
      if (col === '') {
        selectedCollections = Object.create(null);
        selectedCollectionCount = 0;
      } else if (selectedCollections[col]) {
        delete selectedCollections[col];
        selectedCollectionCount--;
      } else {
        selectedCollections[col] = true;
        selectedCollectionCount++;
        if (selectedCollectionCount === allGraphCollections.length) {
          selectedCollections = Object.create(null);
          selectedCollectionCount = 0;
        }
      }
      rebuildGraph();
    });
  }

  if (pageMode === 'collection' && toggleOverviewBtn) {
    var savedHidden = false;
    try { savedHidden = localStorage.getItem('meninx-collection-overview-hidden') === '1'; } catch (_) {}
    setOverviewHidden(savedHidden, false);
    toggleOverviewBtn.addEventListener('click', function () {
      setOverviewHidden(!overviewHidden, true);
    });
  }

  if (collectionTabsEl) {
    collectionTabsEl.addEventListener('click', function (e) {
      var btn = e.target.closest('button[data-collection-tab]');
      if (!btn) return;
      activeCollectionTab = btn.getAttribute('data-collection-tab') || 'hubs';
      renderCollectionTabPanel();
    });
  }

  if (tagsModeEl) {
    tagsModeEl.addEventListener('click', function (e) {
      var btn = e.target.closest('button[data-tag-mode]');
      if (!btn) return;
      activeTagMode = btn.getAttribute('data-tag-mode') || 'domains';
      renderTagsCard();
    });
  }

  if (colorSelect) {
    colorSelect.addEventListener('change', function () {
      userChoseColorMode = true;
      rebuildGraph();
    });
  }
  if (isolatedChk) isolatedChk.addEventListener('change', rebuildGraph);

  var resizeTimer = null;
  window.addEventListener('resize', function () {
    if (overviewHidden) return;
    clearTimeout(resizeTimer);
    resizeTimer = setTimeout(function () {
      syncCanvasResolution();
      fitToViewport();
      draw();
    }, 100);
  });

  // Redraw canvas + legend cleanly whenever the theme toggles light/dark.
  if (window.MutationObserver) {
    var themeObs = new MutationObserver(function () {
      if (overviewHidden) return;
      renderGraphCollectionFilter();
      renderLegend();
      draw();
    });
    themeObs.observe(document.documentElement, { attributes: true, attributeFilter: ['data-theme'] });
  }

  // If a BYO stylesheet animates body/canvas background-color on theme switch,
  // repaint once the transition completes so sampled colors match the settled theme.
  var onBgTransitionEnd = function (e) {
    if (overviewHidden || e.propertyName !== 'background-color') return;
    if (e.target === document.body || e.target === canvas) draw();
  };
  document.body.addEventListener('transitionend', onBgTransitionEnd);
  canvas.addEventListener('transitionend', onBgTransitionEnd);

  loadScope();
})();
