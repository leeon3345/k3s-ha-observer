/* k3s-ha-observer dashboard (TASK-010, ADR-009). Plain JavaScript and SVG: no
   library, no build step, no network request outside this origin.

   Everything the Hub sends is put on the page with textContent or
   createTextNode and never parsed as markup: pod names, causes and evidence
   lines are data. (internal/api/static_test.go refuses the HTML-parsing
   APIs in this file.) */
(function () {
  'use strict';

  var POLL_MS = 5000;          // ADR-009 D3
  var FRESH_MS = 8000;         // how long a new incident stays highlighted
  var SINCE_INCIDENTS = '1h';  // closed incidents listed besides the open ones
  var WINDOW = '15m';          // chart window, ADR-007
  var STALE_MS = 20000;        // a series silent this long is shown as stale

  var params = new URLSearchParams(location.search);
  // Opened from a file (the design mock-up, ADR-009 V2) there is no Hub, so the
  // page runs on the bundled mock data. ?mock=normal|incident|grace|offline
  // chooses a scenario on any origin.
  var mockName = params.get('mock') || (location.protocol === 'file:' ? 'incident' : '');

  var S = {
    summary: null, nodes: [], services: [], incidents: [],
    connected: true, lastOk: 0, loaded: false,
    selNode: null, selSvc: null, pickedNode: false, pickedSvc: false,
    seen: new Set(), fresh: new Map(),
    charts: {}, tab: 'overview', openIncidentId: null
  };

  /* ---------- tiny DOM helpers ---------- */

  function append(el, kids) {
    for (var i = 0; i < kids.length; i++) {
      var k = kids[i];
      if (k == null || k === false) continue;
      if (Array.isArray(k)) { append(el, k); continue; }
      el.append(k.nodeType ? k : document.createTextNode(String(k)));
    }
  }
  function h(tag, props) {
    var el = document.createElement(tag);
    if (props) {
      Object.keys(props).forEach(function (k) {
        var v = props[k];
        if (v == null || v === false) return;
        if (k === 'class') el.className = v;
        else if (k === 'text') el.textContent = v;
        else if (k.slice(0, 2) === 'on') el.addEventListener(k.slice(2), v);
        else el.setAttribute(k, v === true ? '' : v);
      });
    }
    append(el, Array.prototype.slice.call(arguments, 2));
    return el;
  }
  var SVGNS = 'http://www.w3.org/2000/svg';
  function sv(tag, props) {
    var el = document.createElementNS(SVGNS, tag);
    if (props) Object.keys(props).forEach(function (k) { if (props[k] != null) el.setAttribute(k, props[k]); });
    append(el, Array.prototype.slice.call(arguments, 2));
    return el;
  }
  function clear(el) { while (el.firstChild) el.removeChild(el.firstChild); }
  function $(id) { return document.getElementById(id); }

  /* ---------- formatting (KST, ADR-009 D7) ---------- */

  var kstFmt = new Intl.DateTimeFormat('en-GB', {
    timeZone: 'Asia/Seoul', hourCycle: 'h23',
    year: 'numeric', month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', second: '2-digit'
  });
  function kstParts(ms) {
    var o = {};
    kstFmt.formatToParts(new Date(ms)).forEach(function (p) { o[p.type] = p.value; });
    return o;
  }
  function tHMS(ms) { var p = kstParts(ms); return p.hour + ':' + p.minute + ':' + p.second; }
  function tHM(ms) { var p = kstParts(ms); return p.hour + ':' + p.minute; }
  function tFull(ms) { var p = kstParts(ms); return p.month + '-' + p.day + ' ' + p.hour + ':' + p.minute + ':' + p.second + ' KST'; }
  function ms(iso) { return iso ? Date.parse(iso) : NaN; }
  function dur(msv) {
    var s = Math.max(0, Math.round(msv / 1000));
    if (s < 60) return s + '초';
    var m = Math.floor(s / 60);
    if (m < 60) return m + '분' + (s % 60 ? ' ' + (s % 60) + '초' : '');
    var hh = Math.floor(m / 60);
    return hh + '시간' + (m % 60 ? ' ' + (m % 60) + '분' : '');
  }
  function ago(iso) { var t = ms(iso); return isNaN(t) ? '–' : dur(Date.now() - t) + ' 전'; }
  function fix(v, d) { return v == null || isNaN(v) ? '–' : Number(v).toFixed(d); }
  function val(v, unit, d) {
    return h('span', { class: 'num' }, fix(v, d == null ? 0 : d), v == null ? null : h('small', { text: unit }));
  }

  /* ---------- vocabulary ---------- */

  var ST = {
    up: ['UP', '✓', 'up'], healthy: ['정상', '✓', 'up'],
    warn: ['WARN', '▲', 'warn'], down: ['DOWN', '✕', 'down'],
    suspected: ['의심', '?', 'susp'], unreachable: ['도달 불가', '⊘', 'susp'],
    unknown: ['확인 중', '·', 'unk']
  };
  function st(key) { var x = ST[key]; return x ? { t: x[0], i: x[1], c: x[2] } : { t: String(key || '?'), i: '·', c: 'unk' }; }
  function badge(key) {
    var x = st(key);
    return h('span', { class: 'badge ' + x.c }, h('i', { class: 'ic', 'aria-hidden': 'true', text: x.i }), x.t);
  }

  var CAUSE = {
    process_stopped_or_no_backend: '프로세스 중지 또는 백엔드 없음',
    path_blocked_or_host_unresponsive: '경로 차단 또는 호스트 무응답',
    unresponsive: '응답 없음',
    self_reported_unhealthy: '자체 비정상 보고',
    dependency_suspected: '의존 구간 의심',
    short_restart: '짧은 재시작',
    error_rate: '오류율 상승',
    latency: '응답 지연',
    container_cpu: '컨테이너 CPU 높음',
    container_memory: '컨테이너 메모리 높음',
    node_cpu: '노드 CPU 높음',
    node_memory_available: '노드 가용 메모리 부족',
    node_failure_suspected: '노드 장애 의심',
    agent_fault: 'Agent 이상',
    unknown: '원인 미상'
  };
  function causeText(c) {
    if (!c) return '';
    if (c.indexOf('path_suspected:') === 0) return '경로 의심 · ' + c.slice(15);
    return CAUSE[c] || c;
  }
  var KIND = {
    availability: '가용성', latency: '응답 지연', dependency: '의존 구간',
    resource_cpu: 'CPU', resource_mem: '메모리', node: '노드'
  };
  function kindText(k) { return KIND[k] || k || ''; }
  var OUTCOME = {
    ok: '정상', timeout: '시간 초과', refused: '연결 거부', conn_refused: '연결 거부',
    no_route: '경로 없음', unhealthy: '비정상 응답', error: '오류'
  };
  function outcomeText(o) { return OUTCOME[o] || o || '–'; }

  function level(pct) { return pct == null ? '' : pct >= 85 ? 'lv-down' : pct >= 70 ? 'lv-warn' : ''; }

  /* ---------- data access ---------- */

  var backend;
  function realBackend(path) {
    return fetch(path, { credentials: 'same-origin', cache: 'no-store', headers: { Accept: 'application/json' } })
      .then(function (res) {
        if (res.status === 401) {
          // The token changed or the cookie is gone: go back to the form.
          location.reload();
          throw new Error('unauthorized');
        }
        if (!res.ok) throw new Error('HTTP ' + res.status);
        return res.json();
      });
  }
  function loadScript(src) {
    return new Promise(function (resolve, reject) {
      var el = document.createElement('script');
      el.src = src; el.onload = resolve;
      el.onerror = function () { reject(new Error('cannot load ' + src)); };
      document.head.append(el);
    });
  }

  /* ---------- summary and banners ---------- */

  function pill(cls, icon, text, n) {
    return h('span', { class: 'pill ' + cls + (n === 0 ? ' zero' : '') },
      h('i', { class: 'ic', 'aria-hidden': 'true', text: icon }), text, h('b', { text: String(n) }));
  }

  function observerIssues(o) {
    var out = [];
    if (!o) return out;
    if (o.restart_grace) out.push('재시작 유예' + (o.grace_remaining_s ? ' ' + o.grace_remaining_s + '초' : ''));
    if (o.storage === 'disabled') out.push('저장소 없음(메모리만)');
    else if (o.storage === 'degraded' || o.store_lagging) out.push('저장소 지연');
    if (o.k8s_lagging) out.push('K8s 조회 지연');
    if (o.clock_warnings && o.clock_warnings.length) out.push('시계 경고 ' + o.clock_warnings.join(', '));
    return out;
  }

  function renderSummary() {
    var el = $('summary');
    clear(el);
    var s = S.summary;
    if (!s) return;
    $('cluster').textContent = s.cluster || '';

    el.append(
      h('div', { class: 'sum' },
        h('div', { class: 'sum-total' }, h('span', { class: 'big num', text: String(s.nodes.total) }), h('span', { class: 'lab', text: '노드' })),
        h('div', { class: 'pills' },
          pill('up', '✓', '정상', s.nodes.healthy),
          pill('susp', '?', '의심', s.nodes.suspected),
          pill('susp', '⊘', '도달 불가', s.nodes.unreachable))),
      h('div', { class: 'sum' },
        h('div', { class: 'sum-total' }, h('span', { class: 'big num', text: String(s.services.total) }), h('span', { class: 'lab', text: '서비스' })),
        h('div', { class: 'pills' },
          pill('up', '✓', 'UP', s.services.up),
          pill('warn', '▲', 'WARN', s.services.warn),
          pill('down', '✕', 'DOWN', s.services.down),
          s.services.suspected ? pill('susp', '?', '의심', s.services.suspected) : null)),
      h('div', { class: 'sum' },
        h('div', { class: 'sum-total' },
          h('span', { class: 'big num', text: String(s.open_incidents) }), h('span', { class: 'lab', text: '열린 장애' }))),
      observerChip(s.observer));
  }

  function observerChip(o) {
    var issues = S.connected ? observerIssues(o) : ['Hub 연결 끊김'];
    var title = (o && o.notes && o.notes.length) ? o.notes.join('\n') : null;
    var chip = issues.length
      ? h('span', { class: 'pill obs', title: title }, h('i', { class: 'ic', 'aria-hidden': 'true', text: 'ⓘ' }), '관측자 ', h('b', { text: issues.join(' · ') }))
      : h('span', { class: 'pill up' }, h('i', { class: 'ic', 'aria-hidden': 'true', text: '✓' }), '관측자 ', h('b', { text: '정상' }));
    return h('div', { class: 'sum' }, chip);
  }

  function renderBanners() {
    var el = $('banners');
    clear(el);
    var secs = Math.round((Date.now() - S.lastOk) / 1000);
    if (!S.connected) {
      el.append(h('div', { class: 'banner', role: 'alert' },
        h('i', { class: 'ic', 'aria-hidden': 'true', text: 'ⓘ' }),
        h('strong', { text: 'Hub 연결 끊김' }), ', 마지막 갱신 ' + secs + '초 전',
        h('span', { class: 'sub', text: ' · 마지막 화면을 유지하고 계속 다시 연결합니다' })));
    }
    var o = S.summary && S.summary.observer;
    if (o && o.restart_grace) {
      el.append(h('div', { class: 'banner' },
        h('i', { class: 'ic', 'aria-hidden': 'true', text: 'ⓘ' }),
        h('strong', { text: '관측자 재시작 후 유예 중' }),
        h('span', { class: 'sub', text: (o.grace_remaining_s ? ' · 남은 ' + o.grace_remaining_s + '초 · ' : ' · ') +
          '이 동안 Heartbeat 부재와 값 기반 판정은 보류되며, 아래 상태는 마지막으로 알려진 값입니다' })));
    }
  }

  function renderClock() {
    var u = $('updated');
    if (!S.lastOk) { u.textContent = '불러오는 중…'; u.classList.remove('stale'); }
    else {
      u.textContent = Math.round((Date.now() - S.lastOk) / 1000) + '초 전 갱신';
      u.classList.toggle('stale', !S.connected);
    }
    $('now').textContent = tHMS(Date.now()) + ' KST';
  }

  /* ---------- node strip ---------- */

  function meter(label, pct) {
    return h('div', { class: 'meter' + (pct == null ? ' na' : '') },
      h('div', { class: 'meter-h' }, h('span', { text: label }), h('span', { class: 'val' }, val(pct, '%', 0))),
      h('div', { class: 'bar' }, (function () {
        var f = h('i', { class: 'fill ' + level(pct) });
        f.style.width = (pct == null ? 0 : Math.max(0, Math.min(100, pct))) + '%';
        return f;
      })()));
  }

  /* bytes per second as 12 B/s, 3.4 kB/s, 1.2 MB/s; null is "측정 전" */
  function rate(v) {
    if (v == null) return h('span', { class: 'num na', text: '–' });
    var u = ['B/s', 'kB/s', 'MB/s', 'GB/s'], i = 0;
    while (v >= 1000 && i < u.length - 1) { v /= 1000; i++; }
    return h('span', { class: 'num' }, fix(v, i === 0 ? 0 : 1), h('small', { text: u[i] }));
  }

  function renderNodes() {
    var el = $('nodes');
    clear(el);
    S.nodes.forEach(function (n) {
      var x = st(n.state);
      var card = h('button', {
        type: 'button', class: 'node ' + x.c + (S.selNode === n.name ? ' sel' : ''),
        'aria-pressed': S.selNode === n.name ? 'true' : 'false',
        title: n.cause ? causeText(n.cause) : null,
        onclick: function () { S.selNode = n.name; S.pickedNode = true; renderNodes(); loadCharts(); }
      },
        h('div', { class: 'node-id' },
          h('div', { class: 'node-name' }, h('span', { class: 'ellip', text: n.name })),
          h('div', { class: 'node-sub' }, badge(n.state),
            h('span', { class: 'num', text: n.last_heartbeat_at ? 'HB ' + ago(n.last_heartbeat_at) : 'HB 없음' }),
            n.state !== 'healthy' && n.cpu_pct == null && n.mem_pct == null && n.disk_pct == null
              ? h('span', { class: 'nodata-note', text: '측정값 없음' }) : null,
            n.clock_warning ? h('span', { class: 'clockwarn', text: '시계 경고' }) : null),
          h('div', { class: 'node-net', title: '네트워크 I/O (수신 / 송신)' },
            h('span', { class: 'dir', text: '↓' }), rate(n.net_rx_bytes_per_s),
            h('span', { class: 'dir', text: '↑' }), rate(n.net_tx_bytes_per_s))),
        meter('CPU', n.cpu_pct), meter('메모리', n.mem_pct), meter('디스크', n.disk_pct));
      el.append(card);
    });
  }

  /* ---------- service cards ---------- */

  function renderServices() {
    var el = $('services');
    clear(el);
    var counts = { up: 0, warn: 0, down: 0 };
    S.services.forEach(function (s) { if (counts[s.state] != null) counts[s.state]++; });
    el.append(h('div', { class: 'panel-h' },
      h('h2', { text: '서비스' }), h('span', { class: 'meta', text: S.services.length + '개 · 카드를 누르면 응답 시간 차트가 바뀝니다' })));

    var grid = h('div', { class: 'svc-grid' });
    var rows = Math.max(1, Math.ceil(S.services.length / 4));
    grid.style.gridTemplateRows = 'repeat(' + rows + ', minmax(0, 1fr))';
    S.services.forEach(function (s) {
      var x = st(s.state);
      var bad = s.state !== 'up';
      var card = h('button', {
        type: 'button', class: 'svc ' + x.c + (S.selSvc === s.name ? ' sel' : ''),
        'aria-pressed': S.selSvc === s.name ? 'true' : 'false',
        onclick: function () { S.selSvc = s.name; S.pickedSvc = true; renderServices(); loadCharts(); }
      },
        h('div', { class: 'svc-name ellip', title: s.name, text: s.name }),
        h('div', { class: 'svc-state' }, badge(s.state),
          s.cause ? h('span', { class: 'svc-cause ellip', title: causeText(s.cause), text: causeText(s.cause) }) : null),
        h('div', { class: 'svc-kv' },
          h('div', null, h('span', { text: '응답' }), h('span', { class: 'v' + (bad && s.response_ms == null ? ' bad' : '') }, val(s.response_ms, 'ms', 0))),
          h('div', null, h('span', { text: '오류 1m' }), h('span', { class: 'v' + (s.error_rate_1m_pct > 0 && bad ? ' bad' : '') }, val(s.error_rate_1m_pct, '%', 1)))),
        h('div', { class: 'svc-bars' },
          meterSmall('CPU', s.cpu_pct, s.no_limit), meterSmall('MEM', s.mem_pct, s.no_limit)));
      grid.append(card);
    });
    el.append(grid);
  }

  function meterSmall(label, pct, noLimit) {
    var m = meter(label, pct);
    if (noLimit && pct == null) m.querySelector('.val').textContent = 'limit 없음';
    return m;
  }

  /* ---------- incidents ---------- */

  function whyText(inc) {
    var e = inc.evidence || {};
    var bits = [];
    if (e.actual) bits.push(e.actual);
    if (e.threshold) bits.push('기준 ' + e.threshold);
    return bits.join(' · ');
  }

  function incRow(inc, child, onOpen) {
    var x = st(inc.severity);
    var isFresh = (S.fresh.get(inc.id) || 0) > Date.now();
    var openedMs = ms(inc.opened_at);
    var endMs = inc.open ? Date.now() : ms(inc.closed_at);
    var when = tHMS(openedMs);
    var last = isNaN(endMs) ? '–' : dur(endMs - openedMs);
    var recovered = inc.open ? '' : (inc.recovered_at ? tHMS(ms(inc.recovered_at)) : (inc.closed_at ? tHMS(ms(inc.closed_at)) : '–'));
    var row = h('button', {
      type: 'button', 'data-id': inc.id,
      class: 'inc-row ' + (child ? 'child ' : '') + (inc.open ? '' : 'closed ') + (isFresh ? 'fresh' : ''),
      title: whyText(inc),
      onclick: function () { onOpen(inc); }
    },
      h('span', null, badge(inc.severity)),
      h('span', { class: 'tgt ellip' }, inc.target, h('small', { text: kindText(inc.kind) }),
        inc.pending ? h('small', { class: 'pending', title: '아직 DB에 기록하지 못했습니다', text: '저장 대기' }) : null),
      h('span', { class: 'ellip', text: causeText(inc.class) }),
      h('span', { class: 'when num', text: when }),
      h('span', { class: 'dur num', text: last }),
      h('span', { class: 'rec num', text: inc.open ? '진행 중' : recovered }),
      h('span', { class: 'why ellip', text: whyText(inc) }),
      h('span', { class: 'go', 'aria-hidden': 'true', text: '›' }));
    row.setAttribute('aria-label', x.t + ' ' + inc.target + ' ' + kindText(inc.kind));
    return row;
  }

  // Node incidents carry the service incidents they were offered as the cause
  // of (ADR-006 D7); the list nests those under the node row.
  function groupIncidents(list) {
    var byId = {};
    list.forEach(function (i) { byId[i.id] = i; });
    var children = {};
    var top = [];
    list.forEach(function (i) {
      if (i.node_incident_id && byId[i.node_incident_id]) {
        (children[i.node_incident_id] = children[i.node_incident_id] || []).push(i);
      } else {
        top.push(i);
      }
    });
    var rows = [];
    top.forEach(function (i) {
      rows.push({ inc: i, child: false });
      (children[i.id] || []).forEach(function (c) { rows.push({ inc: c, child: true }); });
    });
    return rows;
  }

  function renderIncidents() {
    var el = $('incidents');
    clear(el);
    var open = S.incidents.filter(function (i) { return i.open; }).length;
    var closed = S.incidents.length - open;
    el.append(h('div', { class: 'panel-h' },
      h('h2', { text: '장애' }),
      h('span', { class: 'meta', text: '열림 ' + open + ' · 최근 종료 ' + closed + ' · 행을 누르면 판정 근거를 펼칩니다' })));

    var body = h('div', { class: 'inc-body' });
    if (!S.incidents.length) {
      body.append(h('div', { class: 'inc-empty' },
        h('div', { class: 'ok', text: '✓ 열린 장애 없음' }),
        h('div', { text: '최근 1시간 동안 기록된 장애가 없습니다' })));
      el.append(body);
      return;
    }
    body.append(h('div', { class: 'inc-head' },
      h('span', { text: '심각도' }), h('span', { text: '대상' }), h('span', { text: '원인 분류' }),
      h('span', { text: '시작' }), h('span', { text: '지속' }), h('span', { text: '복구' }), h('span', { text: '판정 근거' }), h('span')));
    // Closed incidents alone would read as if something were still wrong.
    if (!open) body.append(h('div', { class: 'inc-ok', text: '✓ 열린 장애 없음' }));
    var grouped = groupIncidents(S.incidents);
    var rows = [], sep = null, sepRow = -1;
    grouped.forEach(function (r) {
      // Open incidents lead; recently closed ones start under a divider.
      if (!r.inc.open && !sep && open) {
        sep = h('div', { class: 'inc-sep', text: '최근 종료 · 복구된 장애' });
        body.append(sep);
        sepRow = rows.length;
      }
      var row = incRow(r.inc, r.child, openIncident);
      rows.push(row);
      body.append(row);
    });
    el.append(body);

    // Show as many rows as the panel holds. The rest are one click away, so
    // the page itself never scrolls (ADR-009 D1). Every row is measured before
    // any is hidden: hiding one would pull the next one up and make it look as
    // if it fit.
    var bottoms = rows.map(function (r) { return r.getBoundingClientRect().bottom; });
    var limit = body.getBoundingClientRect().bottom - 1;
    var hidden = 0;
    if (bottoms.length && bottoms[bottoms.length - 1] > limit) {
      var room = limit - 26; // the "more" strip takes the last line
      bottoms.forEach(function (b, i) {
        if (b > room) { rows[i].hidden = true; hidden++; }
      });
    }
    if (sep && rows[sepRow].hidden) sep.hidden = true;
    if (hidden) {
      body.append(h('div', { class: 'inc-more' },
        h('button', { type: 'button', onclick: openAllIncidents, text: '외 ' + hidden + '건 더 보기 ›' })));
    }
  }

  function trackFresh() {
    var now = Date.now();
    S.incidents.forEach(function (i) {
      if (!S.seen.has(i.id)) {
        S.seen.add(i.id);
        // The first load is the baseline: only incidents that appear later
        // are "new".
        if (S.loaded && i.open) S.fresh.set(i.id, now + FRESH_MS);
      }
    });
  }
  function freshExpiring() {
    var now = Date.now(), any = false;
    S.fresh.forEach(function (until, id) { if (until <= now) { S.fresh.delete(id); any = true; } });
    return any;
  }

  /* ---------- drawer (incident detail, full list) ---------- */

  var lastFocus = null;
  function showDrawer(title, body) {
    lastFocus = document.activeElement;
    $('drawer-title').textContent = title;
    var b = $('drawer-body');
    clear(b);
    b.append(body);
    $('backdrop').hidden = false;
    $('drawer').hidden = false;
    b.scrollTop = 0;
    $('drawer-close').focus();
  }
  function closeDrawer() {
    $('drawer').hidden = true;
    $('backdrop').hidden = true;
    S.openIncidentId = null;
    if (lastFocus && lastFocus.focus) lastFocus.focus();
  }

  function kv(pairs) {
    var dl = h('dl', { class: 'kv' });
    pairs.forEach(function (p) {
      if (p[1] == null || p[1] === '') return;
      dl.append(h('dt', { text: p[0] }), h('dd', null, p[1]));
    });
    return dl;
  }
  function sec(title, content) { return h('div', { class: 'dsec' }, h('h3', { text: title }), content); }

  function openIncident(inc) {
    S.openIncidentId = inc.id;
    var e = inc.evidence || {};
    var byId = {};
    S.incidents.forEach(function (i) { byId[i.id] = i; });
    var body = h('div');

    var openedMs = ms(inc.opened_at);
    var endMs = inc.open ? Date.now() : ms(inc.closed_at);
    body.append(sec('요약', kv([
      ['ID', h('span', { class: 'mono', text: inc.id })],
      ['대상', inc.target + ' · ' + kindText(inc.kind)],
      ['원인 분류', causeText(inc.class)],
      ['심각도', h('span', null, badge(inc.severity), inc.max_severity && inc.max_severity !== inc.severity ? h('span', { class: 'muted', text: '  (최대 ' + st(inc.max_severity).t + ')' }) : null)],
      ['재발', inc.recurrence ? '직전 장애 종료 직후 다시 열림' : null],
      ['저장', inc.pending ? '저장 대기: 아직 DB에 기록하지 못했습니다(판정은 유효합니다)' : null]
    ])));

    body.append(sec('시각 (KST)', kv([
      ['첫 이상 신호', inc.first_signal_at ? tFull(ms(inc.first_signal_at)) : null],
      ['장애 시작', tFull(openedMs)],
      ['복구 확인', inc.recovered_at ? tFull(ms(inc.recovered_at)) : null],
      ['종료', inc.closed_at ? tFull(ms(inc.closed_at)) : (inc.open ? '아직 열려 있음' : null)],
      [inc.open ? '지속 시간' : '장애 시간', isNaN(endMs) ? null : dur(endMs - openedMs)]
    ])));

    var ev = [
      ['규칙', e.rule], ['기준', e.threshold], ['실제 값', e.actual],
      ['근거 시각', e.result_at ? tFull(ms(e.result_at)) : null], ['비고', e.note]
    ];
    body.append(sec('판정 근거', kv(ev)));

    if (e.points && e.points.length) {
      var tb = h('table', { class: 'tbl' }, h('thead', null, h('tr', null,
        h('th', { text: '지점(Agent)' }), h('th', { text: '결과' }), h('th', { text: '연속' }), h('th', { text: '값' }), h('th', { text: '시각' }))));
      var tbody = h('tbody');
      e.points.forEach(function (p) {
        tbody.append(h('tr', null,
          h('td', { text: p.agent }), h('td', { text: outcomeText(p.outcome) }),
          h('td', { class: 'num', text: String(p.streak) }),
          h('td', { class: 'num', text: p.value_ms ? fix(p.value_ms, 0) + ' ms' : '–' }),
          h('td', { class: 'num', text: p.at ? tHMS(ms(p.at)) : '–' })));
      });
      tb.append(tbody);
      body.append(sec('지점별 결과', tb));
    }
    if (e.k8s && e.k8s.length) {
      var ul = h('ul', { class: 'lines' });
      e.k8s.forEach(function (l) { ul.append(h('li', { text: l })); });
      body.append(sec('Kubernetes 상태', ul));
    }
    if (e.truncated) body.append(h('div', { class: 'callout', text: '근거가 저장 한도를 넘어 일부 줄였습니다.' }));

    var rel = [];
    if (inc.node_incident_id) {
      var parent = byId[inc.node_incident_id];
      rel.push(['원인 후보', h('span', null, '노드 장애 ', parent
        ? h('button', { type: 'button', class: 'link', onclick: function () { openIncident(parent); }, text: parent.target + ' (' + parent.id + ')' })
        : inc.node_incident_id)]);
    }
    if (inc.affected_services && inc.affected_services.length) rel.push(['영향 서비스', inc.affected_services.join(', ')]);
    if (inc.dependency_of && inc.dependency_of.length) rel.push(['영향', inc.dependency_of.join(', ')]);
    if (rel.length) body.append(sec('연관', kv(rel)));

    showDrawer(st(inc.severity).t + ' · ' + inc.target, body);
  }

  function openAllIncidents() {
    var list = h('div', { class: 'dlist' });
    groupIncidents(S.incidents).forEach(function (r) {
      var row = incRow(r.inc, r.child, openIncident);
      row.classList.add('plain');
      list.append(row);
    });
    showDrawer('장애 전체 ' + S.incidents.length + '건', list);
  }

  /* ---------- charts (ADR-009 D2: drawn directly in SVG) ---------- */

  var SERIES_META = {
    cpu: { label: 'CPU', cls: 's-cpu', color: 'var(--s-cpu)' },
    memory: { label: '메모리', cls: 's-memory', color: 'var(--s-mem)' },
    disk: { label: '디스크', cls: 's-disk', color: 'var(--s-disk)' },
    response_ms: { label: '응답 시간 p95', cls: 's-response_ms', color: 'var(--s-rt)' }
  };

  function niceCeil(v) {
    if (!(v > 0)) return 1;
    var e = Math.pow(10, Math.floor(Math.log10(v)));
    var f = v / e;
    var n = f <= 1 ? 1 : f <= 2 ? 2 : f <= 2.5 ? 2.5 : f <= 5 ? 5 : 10;
    return n * e;
  }

  // Split a series into runs so the line breaks where samples are missing
  // (an Agent that stopped reporting) instead of drawing a false slope.
  function runs(points) {
    if (points.length < 2) return points.length ? [points] : [];
    var gaps = [];
    for (var i = 1; i < points.length; i++) gaps.push(points[i][0] - points[i - 1][0]);
    gaps.sort(function (a, b) { return a - b; });
    var med = gaps[Math.floor(gaps.length / 2)] || 5000;
    var limit = Math.max(med * 3, 12000);
    var out = [], cur = [points[0]];
    for (var j = 1; j < points.length; j++) {
      if (points[j][0] - points[j - 1][0] > limit) { out.push(cur); cur = []; }
      cur.push(points[j]);
    }
    out.push(cur);
    return out;
  }

  function renderChartPanel(id, title, targetLabel, legendKeys, resp, err) {
    var el = $(id);
    var prev = S.charts[id];
    clear(el);
    var legend = h('div', { class: 'legend' });
    var genMs = resp ? (ms(resp.generated_at) || Date.now()) : Date.now();
    var silentFor = 0;
    legendKeys.forEach(function (k) {
      var m = SERIES_META[k];
      var sw = h('i');
      sw.style.background = m.color;
      var found = resp && resp.series ? resp.series.filter(function (x) { return x.name === k && x.points && x.points.length; })[0] : null;
      var item = h('span', null, sw, m.label);
      if (found) {
        var lastPt = found.points[found.points.length - 1];
        item.append(' ', h('b', { class: 'num' }, fix(lastPt[1], found.unit === '%' ? 1 : 0), h('small', { text: found.unit })));
        silentFor = Math.max(silentFor, genMs - lastPt[0]);
      }
      legend.append(item);
    });
    // A series that stopped reporting is labelled as such, once: its last
    // value must not read as the current one.
    if (silentFor > STALE_MS) legend.append(h('span', { class: 'stale-note', text: '수집 중단 ' + dur(silentFor) }));
    el.append(h('div', { class: 'panel-h' },
      h('h2', { text: title }), h('span', { class: 'meta', text: targetLabel }),
      resp && resp.clock_warning ? h('span', { class: 'meta clockwarn', text: '시계 경고: x축이 어긋날 수 있음' }) : null,
      h('span', { class: 'sp' }), legend));
    var b = h('div', { class: 'panel-b' });
    var host = h('div', { class: 'chart-host' });
    b.append(host);
    el.append(b);
    var c = { host: host, resp: resp, err: err, keys: legendKeys, hoverX: prev ? prev.hoverX : null };
    S.charts[id] = c;
    drawChart(c);
    host.addEventListener('mousemove', function (ev) {
      var r = host.getBoundingClientRect();
      c.hoverX = ev.clientX - r.left;
      drawHover(c);
    });
    host.addEventListener('mouseleave', function () { c.hoverX = null; drawHover(c); });
  }

  function drawChart(c) {
    var host = c.host;
    clear(host);
    var W = host.clientWidth, H = host.clientHeight;
    if (W < 60 || H < 50) return;
    var series = [];
    if (c.resp && c.resp.series) {
      c.resp.series.forEach(function (s) { if (c.keys.indexOf(s.name) >= 0 && s.points && s.points.length) series.push(s); });
    }
    if (!series.length) {
      host.append(h('div', { class: 'nodata', text: c.err ? '데이터를 불러오지 못했습니다' : '표시할 데이터가 없습니다' }));
      c.geo = null;
      return;
    }
    var gen = ms(c.resp.generated_at) || Date.now();
    var x1 = gen, x0 = gen - 15 * 60 * 1000;
    var isPct = series[0].unit === '%';
    var maxV = 0;
    series.forEach(function (s) {
      s.points.forEach(function (p) { if (p[1] > maxV) maxV = p[1]; });
      (s.thresholds || []).forEach(function (t) { if (t.value > maxV) maxV = t.value; });
    });
    var y1 = isPct ? 100 : niceCeil(maxV * 1.12);
    var m = { l: 42, r: 12, t: 10, b: 22 };
    var iw = W - m.l - m.r, ih = H - m.t - m.b;
    var X = function (t) { return m.l + (t - x0) / (x1 - x0) * iw; };
    var Y = function (v) { return m.t + ih - Math.max(0, Math.min(v, y1)) / y1 * ih; };

    var svg = sv('svg', { viewBox: '0 0 ' + W + ' ' + H, width: W, height: H, role: 'img' });
    var i;
    for (i = 0; i <= 4; i++) {
      var yy = m.t + ih - ih * i / 4;
      svg.append(sv('line', { class: 'grid-line', x1: m.l, x2: W - m.r, y1: yy, y2: yy }));
      var lab = y1 * i / 4;
      svg.append(sv('text', { class: 'axis-label', x: m.l - 6, y: yy + 3.5, 'text-anchor': 'end' },
        (isPct ? Math.round(lab) : (lab >= 100 ? Math.round(lab) : +lab.toFixed(1))) + ''));
    }
    for (i = 0; i <= 5; i++) {
      var t = x0 + (x1 - x0) * i / 5;
      svg.append(sv('text', { class: 'axis-label', x: X(t), y: H - 6, 'text-anchor': i === 0 ? 'start' : i === 5 ? 'end' : 'middle' }, tHM(t)));
    }
    // Threshold lines (ADR-009 D4): dashed, in the colour of the state they
    // lead to, labelled at the left so they never run into the newest data.
    var seenThr = {};
    series.forEach(function (s) {
      (s.thresholds || []).forEach(function (th) {
        var key = th.level + ':' + th.value;
        if (seenThr[key]) return;
        seenThr[key] = true;
        var lv = th.level === 'down' ? 'down' : 'warn'; // only these two classes exist
        svg.append(sv('line', { class: 'thr ' + lv, x1: m.l, x2: W - m.r, y1: Y(th.value), y2: Y(th.value) }));
        svg.append(sv('text', { class: 'thr-label ' + lv, x: m.l + 5, y: Y(th.value) - 4 }, th.label));
      });
    });
    // Stale stretches: where a series has no samples, inside the window or up
    // to now, the chart is shaded and says so instead of drawing a flat line.
    var staleDrawn = {};
    series.forEach(function (s) {
      var rs = runs(s.points);
      var spans = [];
      for (var k = 1; k < rs.length; k++) spans.push([rs[k - 1][rs[k - 1].length - 1][0], rs[k][0][0]]);
      var lastT = rs[rs.length - 1][rs[rs.length - 1].length - 1][0];
      if (x1 - lastT > STALE_MS) spans.push([lastT, x1]);
      spans.forEach(function (sp) {
        var key = sp[0] + ':' + sp[1];
        if (staleDrawn[key]) return;
        staleDrawn[key] = true;
        var xa = X(Math.max(sp[0], x0)), xb = X(sp[1]);
        svg.append(sv('rect', { class: 'stale', x: xa, y: m.t, width: Math.max(0, xb - xa), height: ih }));
        if (xb - xa > 70) svg.append(sv('text', { class: 'stale-label', x: (xa + xb) / 2, y: m.t + 14, 'text-anchor': 'middle' }, '수집 중단'));
      });
    });
    series.forEach(function (s, idx) {
      var meta = SERIES_META[s.name] || { cls: 's-cpu' };
      runs(s.points).forEach(function (run) {
        var d = run.map(function (p, k) { return (k ? 'L' : 'M') + X(p[0]).toFixed(1) + ' ' + Y(p[1]).toFixed(1); }).join('');
        if (series.length === 1 && run.length > 1) {
          svg.append(sv('path', { class: 's-area', d: d + 'L' + X(run[run.length - 1][0]).toFixed(1) + ' ' + (m.t + ih) + 'L' + X(run[0][0]).toFixed(1) + ' ' + (m.t + ih) + 'Z' }));
        }
        svg.append(sv('path', { class: 's-line ' + meta.cls, d: d }));
        // Stretches at or above a configured threshold are redrawn in that
        // threshold's colour, the higher threshold on top. Only thresholds the
        // Hub sent are used; none are invented here.
        (s.thresholds || []).slice().sort(function (a, b) { return a.value - b.value; }).forEach(function (th) {
          var lv = th.level === 'down' ? 'down' : 'warn';
          for (var q = 1; q < run.length; q++) {
            if (run[q - 1][1] >= th.value || run[q][1] >= th.value) {
              svg.append(sv('path', { class: 'over ' + lv, d: 'M' + X(run[q - 1][0]).toFixed(1) + ' ' + Y(run[q - 1][1]).toFixed(1) + 'L' + X(run[q][0]).toFixed(1) + ' ' + Y(run[q][1]).toFixed(1) }));
            }
          }
        });
        if (run.length === 1) svg.append(sv('circle', { class: 'hover-dot ' + meta.cls, cx: X(run[0][0]), cy: Y(run[0][1]), r: 2.5 }));
      });
    });
    svg.append(sv('g', { class: 'hover' }));
    host.append(svg);
    host.append(h('div', { class: 'tip', hidden: true }));
    c.geo = { m: m, iw: iw, ih: ih, x0: x0, x1: x1, y1: y1, X: X, Y: Y, series: series, W: W, H: H, isPct: isPct };
    drawHover(c);
  }

  function nearest(points, t) {
    var lo = 0, hi = points.length - 1;
    while (lo < hi) {
      var mid = (lo + hi) >> 1;
      if (points[mid][0] < t) lo = mid + 1; else hi = mid;
    }
    if (lo > 0 && Math.abs(points[lo - 1][0] - t) <= Math.abs(points[lo][0] - t)) lo--;
    return points[lo];
  }

  function drawHover(c) {
    var g = c.host.querySelector('.hover');
    var tip = c.host.querySelector('.tip');
    if (!g || !tip) return;
    clear(g);
    var geo = c.geo;
    if (!geo || c.hoverX == null || c.hoverX < geo.m.l || c.hoverX > geo.W - geo.m.r) { tip.hidden = true; return; }
    var t = geo.x0 + (c.hoverX - geo.m.l) / geo.iw * (geo.x1 - geo.x0);
    var rows = [], px = null;
    geo.series.forEach(function (s) {
      var p = nearest(s.points, t);
      // A point far from the cursor means the series has a gap there.
      if (!p || Math.abs(p[0] - t) > 20000) return;
      var meta = SERIES_META[s.name] || { cls: 's-cpu', label: s.name, color: 'var(--s-cpu)' };
      px = geo.X(p[0]);
      g.append(sv('circle', { class: 'hover-dot ' + meta.cls, cx: px, cy: geo.Y(p[1]), r: 3.5 }));
      rows.push({ label: meta.label, v: p[1], unit: s.unit, color: meta.color, t: p[0] });
    });
    if (!rows.length) { tip.hidden = true; return; }
    g.insertBefore(sv('line', { class: 'hover-line', x1: px, x2: px, y1: geo.m.t, y2: geo.m.t + geo.ih }), g.firstChild);
    clear(tip);
    tip.append(h('div', { class: 't', text: tHMS(rows[0].t) + ' KST' }));
    rows.forEach(function (r) {
      var sw = h('i');
      sw.style.background = r.color;
      tip.append(h('div', { class: 'r' }, h('span', null, sw, r.label),
        h('span', { class: 'num' }, fix(r.v, r.unit === '%' ? 1 : 0), h('small', { text: r.unit }))));
    });
    tip.hidden = false;
    var left = px + 12;
    if (left + tip.offsetWidth > geo.W - 4) left = px - tip.offsetWidth - 12;
    tip.style.left = Math.max(4, left) + 'px';
    tip.style.top = (geo.m.t + 6) + 'px';
  }

  function redrawCharts() {
    Object.keys(S.charts).forEach(function (id) { drawChart(S.charts[id]); });
  }

  // The chart targets follow the operator's last click; until there is one
  // they follow the worst node and the worst service, so a problem is on a
  // chart without anyone looking for it.
  var RANK = { down: 4, unreachable: 4, suspected: 3, warn: 2, unknown: 1 };
  function worst(list) {
    var best = null, bs = 0;
    list.forEach(function (x) { var r = RANK[x.state] || 0; if (r > bs) { best = x; bs = r; } });
    return best;
  }
  function pickTargets() {
    if (!S.pickedNode || !S.nodes.some(function (n) { return n.name === S.selNode; })) {
      var wn = worst(S.nodes);
      S.selNode = wn ? wn.name : (S.nodes[0] && S.nodes[0].name) || null;
      S.pickedNode = false;
    }
    if (!S.pickedSvc || !S.services.some(function (s) { return s.name === S.selSvc; })) {
      var ws = worst(S.services);
      var fe = S.services.filter(function (s) { return s.name === 'frontend'; })[0];
      S.selSvc = ws ? ws.name : (fe ? fe.name : (S.services[0] && S.services[0].name) || null);
      S.pickedSvc = false;
    }
  }

  var chartSeq = 0;
  function loadCharts() {
    var seq = ++chartSeq;
    var jobs = [
      { id: 'chart-res', title: '노드 자원', target: S.selNode, prefix: 'node:', keys: ['cpu', 'memory', 'disk'] },
      { id: 'chart-rt', title: '응답 시간', target: S.selSvc, prefix: 'service:', keys: ['response_ms'] }
    ];
    return Promise.all(jobs.map(function (j) {
      if (!j.target) { renderChartPanel(j.id, j.title, '', j.keys, null, null); return null; }
      return backend('/api/v1/metrics?target=' + encodeURIComponent(j.prefix + j.target) + '&since=' + WINDOW)
        .then(function (resp) { return { j: j, resp: resp }; },
          function (err) { return { j: j, err: err }; });
    })).then(function (rs) {
      if (seq !== chartSeq) return; // a newer request superseded this one
      rs.forEach(function (r) {
        if (r) renderChartPanel(r.j.id, r.j.title, r.j.target + ' · 최근 15분', r.j.keys, r.resp, r.err);
      });
    });
  }

  /* ---------- polling (ADR-009 D3) ---------- */

  function loadAll() {
    return Promise.all([
      backend('/api/v1/summary'),
      backend('/api/v1/nodes'),
      backend('/api/v1/services'),
      backend('/api/v1/incidents?since=' + SINCE_INCIDENTS)
    ]).then(function (r) {
      S.summary = r[0]; S.nodes = r[1].nodes || []; S.services = r[2].services || []; S.incidents = r[3].incidents || [];
      trackFresh();
      S.connected = true; S.lastOk = Date.now();
      pickTargets();
      renderSummary(); renderBanners(); renderClock(); renderNodes(); renderServices(); renderIncidents();
      S.loaded = true;
      return loadCharts();
    });
  }

  function poll() {
    var started = Date.now();
    loadAll().catch(function () {
      if (S.connected) { S.connected = false; }
      // Keep the last screen; only the banner and the clock change.
      renderBanners(); renderClock(); renderSummary();
    }).then(function () {
      setTimeout(poll, Math.max(500, POLL_MS - (Date.now() - started)));
    });
  }

  function tickSecond() {
    renderClock();
    if (!S.connected) renderBanners();
    if (freshExpiring() && S.loaded && S.tab === 'overview') renderIncidents();
  }

  /* ---------- tabs and start-up ---------- */

  function selectTab(name) {
    S.tab = name;
    ['overview', 'topology'].forEach(function (t) {
      $('view-' + t).hidden = t !== name;
      var b = $('tab-' + t);
      b.classList.toggle('on', t === name);
      b.setAttribute('aria-selected', t === name ? 'true' : 'false');
    });
    if (name === 'overview') { redrawCharts(); if (S.loaded) renderIncidents(); }
  }

  function start() {
    document.querySelectorAll('.tab').forEach(function (b) {
      b.addEventListener('click', function () { selectTab(b.getAttribute('data-tab')); });
    });
    $('drawer-close').addEventListener('click', closeDrawer);
    $('backdrop').addEventListener('click', closeDrawer);
    document.addEventListener('keydown', function (ev) { if (ev.key === 'Escape' && !$('drawer').hidden) closeDrawer(); });

    var rt;
    window.addEventListener('resize', function () {
      clearTimeout(rt);
      rt = setTimeout(function () { redrawCharts(); if (S.loaded && S.tab === 'overview') renderIncidents(); }, 120);
    });
    if (window.ResizeObserver) {
      new ResizeObserver(function () { clearTimeout(rt); rt = setTimeout(redrawCharts, 80); }).observe(document.querySelector('.charts'));
    }
    setInterval(tickSecond, 1000);
    renderClock();
    poll();
  }

  if (mockName) {
    document.title += ' · 목업 ' + mockName;
    // A bar on the page itself, not only in the tab title: a screenshot of mock
    // data must never pass for real data (ADR-009 V1 evidence).
    var bar = $('mockbar');
    bar.textContent = '목업 데이터 — 실제 Hub 데이터가 아닙니다 ';
    bar.append(h('small', { text: '(시나리오: ' + mockName + ')' }));
    bar.hidden = false;
    loadScript('mock-data.js').then(function () { return loadScript('mock.js'); }).then(function () {
      backend = window.ObserverMock.create(mockName);
      start();
    }).catch(function (e) { document.body.textContent = String(e); });
  } else {
    backend = realBackend;
    start();
  }
})();
