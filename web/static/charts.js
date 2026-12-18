(function () {
  'use strict';

  var canvas = document.getElementById('meninx-graph-canvas');
  if (!canvas) return;

  var colorSelect = document.getElementById('meninx-graph-color');
  var orphanChk = document.getElementById('meninx-graph-orphans');
  var clusterSelect = document.getElementById('meninx-graph-cluster');
  var tooltip = document.getElementById('meninx-graph-tooltip');
  var tagsChartEl = document.getElementById('meninx-chart-tags');
  var linksChartEl = document.getElementById('meninx-chart-links');
  var wordsChartEl = document.getElementById('meninx-chart-words');
  var activityChartEl = document.getElementById('meninx-chart-activity');

  var lightPalette = [
    '#0f62fe', '#198038', '#8a3ffc', '#da1e28', '#d97706',
    '#0072c3', '#009d9a', '#ee5396', '#6929c4', '#1192e8'
  ];
  var darkPalette = [
    '#60a5fa', '#4ade80', '#c084fc', '#f87171', '#fbbf24',
    '#38bdf8', '#2dd4bf', '#f472b6', '#a78bfa', '#7dd3fc'
  ];

  var rawGraph = null;
  var simNodes = [];
  var simEdges = [];
  var hovered = null;
  var dragging = null;
  var animFrame = null;

  function colorIndexForKey(key, map) {
    if (map[key] === undefined) {
      map[key] = Object.keys(map).length % lightPalette.length;
    }
    return map[key];
  }

  function rebuildSimulation() {
    if (!rawGraph) return;
    if (animFrame) cancelAnimationFrame(animFrame);

    var showOrphans = !orphanChk || orphanChk.checked;
    var selectedCluster = clusterSelect ? clusterSelect.value : 'all';
    var clusterSet = null;
    if (selectedCluster !== 'all') {
      var idx = parseInt(selectedCluster, 10);
      if (rawGraph.clusters && rawGraph.clusters[idx]) {
        clusterSet = new Set(rawGraph.clusters[idx]);
      }
    }

    var colorMode = colorSelect ? colorSelect.value : 'collection';
    var colorMap = {};
    var width = canvas.clientWidth || 900;
    var height = canvas.clientHeight || 520;
    canvas.width = width * (window.devicePixelRatio || 1);
    canvas.height = height * (window.devicePixelRatio || 1);

    var filteredNodes = rawGraph.nodes.filter(function (n) {
      if (!showOrphans && n.orphan) return false;
      if (clusterSet && !clusterSet.has(n.id)) return false;
      return true;
    });

    var nodeById = {};
    simNodes = filteredNodes.map(function (n, i) {
      var angle = (i / Math.max(1, filteredNodes.length)) * Math.PI * 2;
      var rad = Math.min(width, height) * 0.34 * (0.4 + 0.6 * ((i * 73) % 100) / 100);
      var key = colorMode === 'domain' ? (n.domain || 'untagged') : n.collection;
      var sn = {
        id: n.id,
        title: n.title,
        url: n.url,
        collection: n.collection,
        domain: n.domain || '',
        degree: n.degree,
        r: Math.min(18, 4.5 + Math.sqrt(n.degree + 1) * 2.4),
        colorIdx: colorIndexForKey(key, colorMap),
        x: width / 2 + Math.cos(angle) * rad,
        y: height / 2 + Math.sin(angle) * rad,
        vx: 0,
        vy: 0
      };
      nodeById[n.id] = sn;
      return sn;
    });

    simEdges = [];
    (rawGraph.edges || []).forEach(function (e) {
      if (nodeById[e.source] && nodeById[e.target]) {
        simEdges.push({ s: nodeById[e.source], t: nodeById[e.target] });
      }
    });

    var ctx = canvas.getContext('2d');
    var dpr = window.devicePixelRatio || 1;
    var ticks = 0;

    function step() {
      var cx = width / 2;
      var cy = height / 2;
      if (ticks < 240) {
        ticks++;
        for (var i = 0; i < simNodes.length; i++) {
          var a = simNodes[i];
          a.vx += (cx - a.x) * 0.0025;
          a.vy += (cy - a.y) * 0.0025;
          for (var j = i + 1; j < simNodes.length; j++) {
            var b = simNodes[j];
            var dx = a.x - b.x;
            var dy = a.y - b.y;
            var dist2 = dx * dx + dy * dy + 25;
            var force = 420 / dist2;
            var fx = dx * force;
            var fy = dy * force;
            a.vx += fx; a.vy += fy;
            b.vx -= fx; b.vy -= fy;
          }
        }
        for (var eIdx = 0; eIdx < simEdges.length; eIdx++) {
          var edge = simEdges[eIdx];
          var edx = edge.t.x - edge.s.x;
          var edy = edge.t.y - edge.s.y;
          var dist = Math.sqrt(edx * edx + edy * edy) || 1;
          var pull = (dist - 75) * 0.015;
          var px = (edx / dist) * pull;
          var py = (edy / dist) * pull;
          edge.s.vx += px; edge.s.vy += py;
          edge.t.vx -= px; edge.t.vy -= py;
        }
        simNodes.forEach(function (n) {
          if (n === dragging) return;
          n.vx *= 0.82;
          n.vy *= 0.82;
          n.x = Math.max(n.r + 6, Math.min(width - n.r - 6, n.x + n.vx));
          n.y = Math.max(n.r + 6, Math.min(height - n.r - 6, n.y + n.vy));
        });
      }

      ctx.save();
      ctx.scale(dpr, dpr);
      ctx.clearRect(0, 0, width, height);

      var dark = document.documentElement.getAttribute('data-theme') === 'dark';
      ctx.strokeStyle = dark ? 'rgba(255,255,255,0.18)' : 'rgba(0,0,0,0.16)';
      ctx.lineWidth = 1;
      simEdges.forEach(function (edge) {
        ctx.beginPath();
        ctx.moveTo(edge.s.x, edge.s.y);
        ctx.lineTo(edge.t.x, edge.t.y);
        ctx.stroke();
      });

      var activePalette = dark ? darkPalette : lightPalette;
      simNodes.forEach(function (n) {
        ctx.beginPath();
        ctx.arc(n.x, n.y, n.r, 0, Math.PI * 2);
        ctx.fillStyle = activePalette[n.colorIdx];
        ctx.fill();
        if (n === hovered) {
          ctx.lineWidth = 2;
          ctx.strokeStyle = dark ? '#ffffff' : '#111111';
          ctx.stroke();
        }
      });

      if (hovered) {
        ctx.font = '12px system-ui, sans-serif';
        ctx.fillStyle = dark ? '#ffffff' : '#111111';
        ctx.fillText(hovered.title, hovered.x + hovered.r + 6, hovered.y + 4);
      }
      ctx.restore();
      animFrame = requestAnimationFrame(step);
    }
    step();
  }

  function hitNode(evt) {
    var rect = canvas.getBoundingClientRect();
    var x = evt.clientX - rect.left;
    var y = evt.clientY - rect.top;
    for (var i = simNodes.length - 1; i >= 0; i--) {
      var n = simNodes[i];
      var dx = x - n.x;
      var dy = y - n.y;
      if (dx * dx + dy * dy <= (n.r + 4) * (n.r + 4)) return n;
    }
    return null;
  }

  var downPos = null;
  canvas.addEventListener('mousedown', function (e) {
    var n = hitNode(e);
    downPos = { x: e.clientX, y: e.clientY };
    if (n) dragging = n;
  });
  window.addEventListener('mouseup', function (e) {
    if (dragging && downPos) {
      var moved = Math.hypot(e.clientX - downPos.x, e.clientY - downPos.y);
      if (moved < 5 && dragging.url) {
        window.location.assign(dragging.url);
      }
    }
    dragging = null;
  });
  canvas.addEventListener('mousemove', function (e) {
    var rect = canvas.getBoundingClientRect();
    if (dragging) {
      dragging.x = e.clientX - rect.left;
      dragging.y = e.clientY - rect.top;
      return;
    }
    hovered = hitNode(e);
    canvas.style.cursor = hovered ? 'pointer' : 'grab';
    if (tooltip) {
      tooltip.textContent = hovered
        ? hovered.title + ' (' + hovered.collection + ', degree ' + hovered.degree + ')'
        : 'Click any node to open document; drag to rearrange.';
    }
  });

  function renderBars(container, rows, linkBuilder) {
    if (!container) return;
    container.textContent = '';
    if (!rows || rows.length === 0) {
      container.textContent = 'No data available.';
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
      labelEl.style.overflow = 'hidden';
      labelEl.style.textOverflow = 'ellipsis';
      labelEl.style.whiteSpace = 'nowrap';
      row.appendChild(labelEl);

      var track = document.createElement('div');
      track.className = 'meninx-bar-track';
      var fill = document.createElement('div');
      fill.className = 'meninx-bar-fill';
      fill.style.width = Math.max(2, Math.round((r.count / max) * 100)) + '%';
      track.appendChild(fill);
      row.appendChild(track);

      var count = document.createElement('span');
      count.className = 'meninx-count';
      count.textContent = String(r.count);
      row.appendChild(count);

      container.appendChild(row);
    });
  }

  Promise.all([
    fetch('/api/graph').then(function (r) { return r.json(); }),
    fetch('/api/stats').then(function (r) { return r.json(); })
  ]).then(function (pair) {
    rawGraph = pair[0];
    var stats = pair[1];

    if (clusterSelect && rawGraph.clusters) {
      rawGraph.clusters.forEach(function (c, i) {
        if (c.length < 2) return;
        var opt = document.createElement('option');
        opt.value = String(i);
        opt.textContent = 'Cluster #' + (i + 1) + ' (' + c.length + ' docs)';
        clusterSelect.appendChild(opt);
      });
    }

    rebuildSimulation();

    renderBars(
      tagsChartEl,
      (stats.tags || []).slice(0, 20).map(function (t) { return { label: t.tag, count: t.count }; }),
      function (r) { return '/?tag=' + encodeURIComponent(r.label); }
    );
    renderBars(linksChartEl, (stats.link_histogram || []).map(function (b) { return { label: b.bucket, count: b.count }; }));
    renderBars(wordsChartEl, (stats.word_histogram || []).map(function (b) { return { label: b.bucket, count: b.count }; }));

    if (activityChartEl) {
      var actRows = [];
      if (stats.git_activity && stats.git_activity.length > 0) {
        stats.git_activity.slice(-18).forEach(function (p) {
          actRows.push({ label: p.date + ' (git)', count: p.count });
        });
      }
      if (stats.entry_activity && stats.entry_activity.length > 0) {
        stats.entry_activity.slice(-12).forEach(function (p) {
          actRows.push({ label: p.period + ' (entries)', count: p.count });
        });
      }
      if (actRows.length === 0) {
        var card = activityChartEl.closest('.meninx-card');
        if (card) card.style.display = 'none';
      } else {
        renderBars(activityChartEl, actRows);
      }
    }
  }).catch(function () {});

  if (colorSelect) colorSelect.addEventListener('change', rebuildSimulation);
  if (orphanChk) orphanChk.addEventListener('change', rebuildSimulation);
  if (clusterSelect) clusterSelect.addEventListener('change', rebuildSimulation);
  window.addEventListener('resize', rebuildSimulation);
})();
