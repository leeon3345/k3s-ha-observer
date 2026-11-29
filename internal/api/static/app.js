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
  var LOAD_LIMIT_MS = 10000;   // "수신 중…" longer than this becomes "데이터 없음(원인)"

  var params = new URLSearchParams(location.search);
  // The Hub serves app.js as app.js?v=<content hash>. Scripts this file loads
  // itself carry the same version, so no version string is written by hand.
  var ASSET_V = (function () {
    var cs = document.currentScript;
    try { return cs ? new URL(cs.src).searchParams.get('v') || '' : ''; } catch (e) { return ''; }
  })();
  // Opened from a file (the design mock-up, ADR-009 V2) there is no Hub, so the
  // page runs on the bundled mock data. ?mock=normal|incident|grace|offline
  // chooses a scenario on any origin.
  var mockName = params.get('mock') || (location.protocol === 'file:' ? 'incident' : '');

  var S = {
    summary: null, nodes: [], services: [], incidents: [],
    connected: true, lastOk: 0, loaded: false, startedAt: Date.now(), lastErr: '',
    selNode: null, selSvc: null, pickedNode: false, pickedSvc: false,
    seen: new Set(), fresh: new Map(),
    charts: {}, tab: 'overview', openIncidentId: null,
    topo: null, topoErr: false, topSel: null, topEdge: null, topShowObs: false, topShowSys: false, topScale: null, topEff: 1, topFit: 1, topQuery: '', topHover: null, topAllLabels: false, topFold: false, topPan: null, topView: null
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

  /* Line icons, one colour (currentColor), drawn here instead of emoji or
     text glyphs so they look the same on every OS and font. 24-unit grid. */
  var ICONS = {
    ok: ['M5 12.5l4.5 4.5L19 7.5'],
    caution: ['M12 4l9 16H3z', 'M12 10v4', 'M12 17.2v.3'],
    critical: ['M6 6l12 12', 'M18 6L6 18'],
    unknown: ['M12 12h.01'],
    suspect: ['M9.2 9a2.8 2.8 0 1 1 3.9 2.6c-.7.3-1.1.9-1.1 1.6v.6', 'M12 17v.3'],
    unreach: ['M12 3a9 9 0 1 0 0 18a9 9 0 1 0 0-18', 'M5.6 5.6l12.8 12.8'],
    info: ['M12 3a9 9 0 1 0 0 18a9 9 0 1 0 0-18', 'M12 11v6', 'M12 7.5v.3'],
    chevron: ['M9 6l6 6-6 6'],
    down: ['M12 5v14', 'M6 13l6 6 6-6'],
    up: ['M12 19V5', 'M6 11l6-6 6 6'],
    close: ['M6 6l12 12', 'M18 6L6 18'],
    entry: ['M4 12h13', 'M12 6l6 6-6 6']
  };
  function icon(name, cls) {
    var s = sv('svg', { class: 'icon' + (cls ? ' ' + cls : ''), viewBox: '0 0 24 24', 'aria-hidden': 'true', focusable: 'false' });
    (ICONS[name] || ICONS.unknown).forEach(function (d) { s.append(sv('path', { d: d })); });
    return s;
  }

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

  /* State → [label, icon, class]. The class picks the one status colour:
       up        --status-ok        UP, 정상
       warn      --status-caution   WARN (지연·자원), 의심 (10초)
       unr       --status-critical  도달 불가 (15초, 원인 단정 불가)
       down      --status-critical  DOWN
     Three state colours (green, yellow, red) and nothing else on the page is
     coloured but the mock bar (TASK-016 Q1). 도달 불가 is told from DOWN by its
     word and icon, not by a fourth colour. */
  var ST = {
    up: ['UP', 'ok', 'up'], healthy: ['정상', 'ok', 'up'],
    warn: ['WARN', 'caution', 'warn'], down: ['DOWN', 'critical', 'down'],
    suspected: ['의심', 'suspect', 'susp'], unreachable: ['도달 불가', 'unreach', 'unr'],
    unknown: ['확인 중', 'unknown', 'unk']
  };
  function st(key) { var x = ST[key]; return x ? { t: x[0], i: x[1], c: x[2] } : { t: String(key || '?'), i: 'unknown', c: 'unk' }; }
  // A state as icon + word. The original value stays in the tooltip.
  function badge(key) {
    var x = st(key);
    return h('span', { class: 'state ' + x.c, title: key || null }, icon(x.i), h('span', { text: x.t }));
  }
  var RANK = { down: 4, unreachable: 4, suspected: 3, warn: 2, unknown: 1 };
  function rankOf(state) { return RANK[state] || 0; }

  /* Evidence lines the engine writes in English (internal/engine: evidence
     builders in heartbeat.go, service.go, resource.go) are shown in Korean when
     they follow a known format; anything else is shown as sent, never guessed
     at. The original text is kept for the tooltip. Display only: the API and
     the stored values do not change. */
  var RULE = {
    'ADR-005 D1 Unreachable': 'Heartbeat 부재 · 도달 불가', 'ADR-005 D4 recovery': 'Heartbeat 복구',
    'ADR-006 D2 DOWN': '연속 실패 · DOWN', 'ADR-006 D2 Suspected': '연속 실패 · 의심', 'ADR-006 D2 단기 재시작': '단기 재시작',
    'ADR-006 D4-1 오류율 WARN': '오류율 WARN', 'ADR-006 D4 지연 WARN': '응답 지연 WARN', 'ADR-006 D6 close': '복구 확인 · 종료 규칙',
    'ADR-006 D3 의존 구간 장애 의심': '의존 구간 장애 의심'
  };
  // A Go duration ("47.123s", "1m2s") in Korean units.
  function gd(d) { return d.replace(/([\d.]+)(ms|h|m|s)/g, function (x, n, u) { return n + ({ ms: 'ms', h: '시간', m: '분', s: '초' })[u]; }); }
  var LOCAL = [
    // rule
    [/^ADR-\d+ D[\d-]+ \S.*$/, function (m) {
      var r = /^ADR-006 D5 (\w+)$/.exec(m);
      return RULE[m] || (r && CAUSE[r[1]] ? '자원 · ' + CAUSE[r[1]] : m);
    }],
    // node (heartbeat): threshold, actual, note
    [/^suspected (\d+)s, unreachable (\d+)s, recovery (\d+) receipts$/, '의심 $1초 · 도달 불가 $2초 · 복구 $3회 연속 수신'],
    [/^no receipt for (\S+) \(threshold (\S+)\)$/, function (m, a, b) { return '수신 없음 ' + gd(a) + ' (기준 ' + gd(b) + ')'; }],
    [/^(\d+) consecutive receipts under (\d+)s apart$/, '$2초 이내 간격으로 $1회 연속 수신'],
    [/^last receipt (\S+)$/, function (m, t) {
      if (t === 'never') return '수신 기록 없음';
      var x = ms(t);
      return '마지막 수신 ' + (isNaN(x) ? t : tHMS(x) + ' KST');
    }],
    [/^auth failures seen hub-wide: (\d+) \(requests arrive but fail authentication\)$/, 'Hub 전체 인증 실패 $1건 (요청은 도착했지만 인증 실패)'],
    [/^token review unavailable: new judgments held$/, '토큰 검토 불가 · 새 판정 보류'],
    [/^observer restart grace$/, 'Observer 재시작 직후 유예 중'],
    [/^k8s cache not ready$/, 'Kubernetes 캐시 준비 안 됨'],
    [/^k8s cache stale \(age (\S+)\)$/, function (m, a) { return 'Kubernetes 캐시 오래됨 (경과 ' + gd(a) + ')'; }],
    // service availability / latency / dependency
    [/^DOWN: (\d+) points x (\d+) consecutive failures; error rate open (\d+)% close (\d+)%$/, 'DOWN: $1개 지점 × 연속 실패 $2회 · 오류율 개시 $3% · 종료 $4%'],
    [/^(\d+) of (\d+) points failing$/, '$2개 지점 중 $1개 실패'],
    [/^x(\d+) and \+(\S+) over baseline \(connect (\S+), health (\S+), business (\S+)\); (\d+) points x (\d+) consecutive$/,
      '기준선 대비 $1배 그리고 +$2 초과 (연결 $3, 헬스 $4, 업무 $5) · $6개 지점 × 연속 $7회'],
    [/^(\d+) of (\d+) points slow$/, '$2개 지점 중 $1개 느림'],
    [/^health ok at (\d+)\+ points and business call failing (\d+) consecutive at (\d+)\+ points$/, '헬스 정상 지점 $1개 이상 · 업무 호출 연속 $2회 실패 지점 $3개 이상'],
    [/^business call failing at (\d+) points$/, '$1개 지점에서 업무 호출 실패'],
    [/^(\d+) agents not healthy: verdict capped at Suspected$/, '정상이 아닌 Agent $1개 · 판정은 의심까지로 제한'],
    [/^k8s evidence: (.+)$/, 'Kubernetes 근거: $1'],
    [/^baseline source: configured initial value \(기준선 초기값\)$/, '기준선: 설정된 초기값'],
    [/^absorbed by (\S+) \((.+)\)$/, '장애 $1 ($2)에 흡수됨'],
    [/^related services \(candidates\): (.+)$/, '관련 서비스(후보): $1'],
    // resource
    [/^(usage\/limit|working set\/limit|usage) >= (\d+)% for (\d+) samples \(close below (\d+)%\)$/, function (m, k, a, n, c) {
      return ({ 'usage/limit': '사용량/limit', 'working set/limit': '작업 집합/limit', usage: '사용률' })[k] + ' ' + a + '% 이상 · ' + n + '회 연속 샘플 (종료: ' + c + '% 미만)';
    }],
    [/^available < (\d+)% for (\d+) samples \(close at or above (\d+)%\)$/, '가용 $1% 미만 · $2회 연속 샘플 (종료: $3% 이상)'],
    [/^([\d.]+)% over (\d+) consecutive samples$/, '$1% · $2회 연속 샘플'],
    [/^limits: cpu ([\d.]+) cores, memory (\d+) bytes$/, function (m, c, b) { return 'limit: CPU ' + c + '코어 · 메모리 ' + (+b ? Math.round(b / 1048576) + ' MiB' : '없음'); }],
    [/^(pod|node) cpu psi some\.avg10 ([\d.]+)$/, function (m, k, v) { return (k === 'pod' ? 'Pod' : '노드') + ' CPU PSI(some.avg10) ' + v; }]
  ];
  function loc1(s) {
    for (var i = 0; i < LOCAL.length; i++) {
      if (LOCAL[i][0].test(s)) return s.replace(LOCAL[i][0], LOCAL[i][1]);
    }
    return null;
  }
  // Whole text first, else each "; "-joined line alone (unknown ones as sent).
  function localize(s) {
    if (!s) return s;
    var k = loc1(s);
    if (k != null) return k;
    var parts = s.split('; '), hit = false;
    if (parts.length < 2) return s;
    parts = parts.map(function (p) { var q = loc1(p); if (q == null) return p; hit = true; return q; });
    return hit ? parts.join(' · ') : s;
  }
  // Korean text; the engine's words in the tooltip.
  function ltext(s) {
    var k = localize(s);
    return k === s ? h('span', { text: s }) : h('span', { title: s, text: k });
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
    no_route: '경로 없음', unhealthy: '비정상 응답', error: '오류',
    reset: '연결 재설정', not_serving: '서비스 불가', http_status: 'HTTP 상태 오류'
  };
  function outcomeText(o) {
    if (!o) return '–';
    var m = /^(within baseline|slow) \(connect (\S+) health (\S+) business (\S+)\)$/.exec(o);
    if (m) return (m[1] === 'slow' ? '느림' : '기준선 이내') + ' (연결 ' + m[2] + ' · 헬스 ' + m[3] + ' · 업무 ' + m[4] + ')';
    m = /^(business )?([a-z_]+)(?:\/(\d+))?(?: \(error rate (\d+)% of (\d+)\))?$/.exec(o);
    if (!m || !OUTCOME[m[2]]) return OUTCOME[o] || o;
    return (m[1] ? '업무 호출 ' : '') + OUTCOME[m[2]] + (m[3] ? ' (' + m[3] + ')' : '') + (m[4] ? ' · 오류율 ' + m[4] + '% (' + m[5] + '건 중)' : '');
  }

  // Bars stay grey: the Hub decides what is too high (its thresholds are on
  // the charts and in the incidents), the screen does not invent another.
  function level() { return ''; }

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

  /* ---------- KPI row, observer, banners ---------- */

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

  // KPI card: a status bar on the left, one 48 px number, a 12 px label.
  // Only min-height is set in CSS, so a long Korean label wraps instead of
  // being cut off (Safari measures Korean line boxes taller than Chrome).
  function kpi(opts) {
    return h('div', { class: 'kpi ' + (opts.state || 'unk') + (opts.lead ? ' lead' : ''), title: opts.title || null },
      h('div', { class: 'kpi-k', text: opts.label }),
      h('div', { class: 'kpi-v' },
        h('span', { class: 'kpi-n num', text: opts.value }),
        opts.unit ? h('span', { class: 'kpi-u', text: opts.unit }) : null),
      h('div', { class: 'kpi-s', text: opts.sub }));
  }
  function stateClassOf(list, field) {
    var top = 0, cls = 'up';
    list.forEach(function (x) {
      var r = rankOf(x[field || 'state']);
      if (r > top) { top = r; cls = st(x[field || 'state']).c; }
    });
    return cls;
  }
  function counts(parts) {
    var bits = parts.filter(function (p) { return p[1] > 0; }).map(function (p) { return p[0] + ' ' + p[1]; });
    return bits;
  }

  function renderKpis() {
    var el = $('kpis');
    clear(el);
    var s = S.summary;
    if (!s) { el.append(emptyState('kpi-empty')); return; }
    $('cluster').textContent = s.cluster || '';

    var openInc = S.incidents.filter(function (i) { return i.open; });
    var bySev = {};
    openInc.forEach(function (i) { bySev[i.severity] = (bySev[i.severity] || 0) + 1; });
    var incBits = counts([['DOWN', bySev.down], ['도달 불가', bySev.unreachable], ['의심', bySev.suspected], ['WARN', bySev.warn]]);
    el.append(kpi({
      lead: true, label: '열린 장애', value: String(s.open_incidents),
      state: openInc.length ? stateClassOf(openInc, 'severity') : 'up',
      sub: openInc.length ? incBits.join(' · ') : '현재 진행 중인 장애가 없습니다',
      title: '최근 1시간 종료 ' + (S.incidents.length - openInc.length) + '건 별도'
    }));

    var sv_ = s.services;
    var svcBits = counts([['DOWN', sv_.down], ['의심', sv_.suspected], ['WARN', sv_.warn], ['확인 중', sv_.unknown]]);
    el.append(kpi({
      label: '서비스 정상', value: String(sv_.up), unit: '/ ' + sv_.total,
      state: stateClassOf(S.services),
      sub: svcBits.length ? svcBits.join(' · ') : '모든 서비스 응답 정상'
    }));

    var nd = s.nodes;
    var nodeBits = counts([['도달 불가', nd.unreachable], ['의심', nd.suspected], ['확인 중', nd.unknown]]);
    el.append(kpi({
      label: '노드 정상', value: String(nd.healthy), unit: '/ ' + nd.total,
      state: stateClassOf(S.nodes),
      sub: nodeBits.length ? nodeBits.join(' · ') : 'Heartbeat 정상 수신'
    }));

    // The slowest live service: the one number that says whether calls are
    // getting slower before anything is DOWN.
    var slow = null;
    S.services.forEach(function (x) { if (x.response_ms != null && (!slow || x.response_ms > slow.response_ms)) slow = x; });
    el.append(kpi({
      label: '가장 느린 응답 (p95)',
      value: slow ? fix(slow.response_ms, slow.response_ms < 10 ? 1 : 0) : '–', unit: slow ? 'ms' : null,
      state: slow ? st(slow.state).c : 'unk',
      sub: slow ? slow.name : '응답 측정값 없음'
    }));
  }

  function renderObserver() {
    var el = $('observer');
    clear(el);
    var o = S.summary && S.summary.observer;
    var issues = S.connected ? observerIssues(o) : ['Hub 연결 끊김'];
    var title = (o && o.notes && o.notes.length) ? o.notes.join('\n') : null;
    var cls = !S.connected ? 'down' : issues.length ? 'warn' : 'up';
    if (!S.summary && S.connected) return;
    el.append(h('span', { class: 'state ' + cls, title: title },
      icon(cls === 'up' ? 'ok' : cls === 'down' ? 'critical' : 'caution'),
      h('span', { text: '관측자 ' + (issues.length ? issues.join(' · ') : '정상') })));
  }

  function banner(strong, sub, alert) {
    return h('div', { class: 'banner', role: alert ? 'alert' : null },
      icon('info'), h('strong', { text: strong }), sub ? h('span', { class: 'sub', text: sub }) : null);
  }

  function renderBanners() {
    var el = $('banners');
    clear(el);
    var secs = Math.round((Date.now() - S.lastOk) / 1000);
    if (!S.connected && S.lastOk) {
      el.append(banner('Hub 연결 끊김 · 마지막 갱신 ' + secs + '초 전', '마지막 화면을 유지하고 계속 다시 연결합니다', true));
    }
    var o = S.summary && S.summary.observer;
    if (o && o.restart_grace) {
      el.append(banner('관측자 재시작 후 유예 중',
        (o.grace_remaining_s ? '남은 ' + o.grace_remaining_s + '초 · ' : '') +
        '이 동안 Heartbeat 부재와 값 기반 판정은 보류되며, 아래 상태는 마지막으로 알려진 값입니다'));
    }
  }

  // Before the first answer the panels say "수신 중…"; after LOAD_LIMIT_MS
  // without one they say why there is nothing, with the reason in a tooltip.
  function emptyState(cls) {
    var late = Date.now() - S.startedAt > LOAD_LIMIT_MS;
    if (!late) return h('div', { class: 'empty ' + (cls || '') }, h('span', { text: '수신 중…' }));
    var why = S.lastErr ? 'Hub 응답 없음' : '응답 지연';
    return h('div', { class: 'empty ' + (cls || ''), title: '시작 후 ' + Math.round(LOAD_LIMIT_MS / 1000) + '초 동안 Hub에서 첫 응답을 받지 못했습니다' + (S.lastErr ? ' (' + S.lastErr + ')' : '') },
      h('span', { text: '데이터 없음(' + why + ')' }));
  }

  function renderClock() {
    var u = $('updated');
    if (!S.lastOk) {
      var late = Date.now() - S.startedAt > LOAD_LIMIT_MS;
      u.textContent = late ? '데이터 없음(Hub 응답 없음)' : '수신 중…';
      u.title = late ? '첫 응답을 아직 받지 못했습니다' + (S.lastErr ? ' (' + S.lastErr + ')' : '') : '';
      u.classList.toggle('stale', late);
    } else {
      u.textContent = Math.round((Date.now() - S.lastOk) / 1000) + '초 전 갱신';
      u.title = '5초마다 자동 갱신';
      u.classList.toggle('stale', !S.connected);
    }
    $('now').textContent = tHMS(Date.now()) + ' KST';
  }

  /* ---------- nodes ---------- */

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

  // One line of node status: the most important fact only (state, then
  // missing data, then clock warning), never several at once.
  function nodeNote(n) {
    if (n.state !== 'healthy' && n.cpu_pct == null && n.mem_pct == null && n.disk_pct == null) return '측정값 없음';
    if (n.clock_warning) return '시계 경고';
    return n.last_heartbeat_at ? '수신 ' + ago(n.last_heartbeat_at) : '수신 기록 없음';
  }
  // One status line under the name: a bad state first (with its word), and
  // for a healthy node only the heartbeat age, the bar already says ok.
  function nodeLine(n) {
    if (n.state !== 'healthy') return h('span', { class: 'node-st', title: 'Heartbeat · ' + nodeNote(n) }, badge(n.state));
    return h('span', { class: 'node-st num', title: 'Heartbeat 수신 시각 기준 · 정상 (healthy)', text: nodeNote(n) });
  }

  function renderNodes() {
    var el = $('nodes');
    clear(el);
    el.append(h('div', { class: 'panel-h' },
      h('h2', { text: '노드' }), h('span', { class: 'meta', text: '누르면 자원 차트가 바뀝니다' })));
    if (!S.loaded && !S.nodes.length) { el.append(emptyState()); return; }
    var list = h('div', { class: 'node-list' });
    S.nodes.forEach(function (n) {
      var x = st(n.state);
      list.append(h('button', {
        type: 'button', class: 'node ' + x.c + (S.selNode === n.name ? ' sel' : ''),
        'aria-pressed': S.selNode === n.name ? 'true' : 'false',
        title: n.cause ? causeText(n.cause) + ' (' + n.cause + ')' : null,
        onclick: function () { S.selNode = n.name; S.pickedNode = true; renderNodes(); loadCharts(); }
      },
        h('div', { class: 'node-id' },
          h('span', { class: 'node-name ellip', text: n.name }), nodeLine(n)),
        meter('CPU', n.cpu_pct), meter('메모리', n.mem_pct), meter('디스크', n.disk_pct),
        h('div', { class: 'node-net', title: '네트워크 I/O (수신 / 송신)' },
          h('span', null, icon('down'), rate(n.net_rx_bytes_per_s)),
          h('span', null, icon('up'), rate(n.net_tx_bytes_per_s)))));
    });
    el.append(list);
  }

  /* ---------- service cards ---------- */

  function renderServices() {
    var el = $('services');
    clear(el);
    var bad = S.services.filter(function (s) { return s.state !== 'up'; }).length;
    el.append(h('div', { class: 'panel-h' },
      h('h2', { text: '서비스' }),
      h('span', { class: 'meta', text: S.services.length + '개' + (bad ? ' · 이상 ' + bad + '개를 앞에 둡니다' : '') + ' · 누르면 응답 시간 차트가 바뀝니다' })));
    if (!S.loaded && !S.services.length) { el.append(emptyState()); return; }

    // Worst first, then by name: a problem is always top-left.
    var list = S.services.slice().sort(function (a, b) {
      return (rankOf(b.state) - rankOf(a.state)) || (a.name < b.name ? -1 : a.name > b.name ? 1 : 0);
    });
    var grid = h('div', { class: 'svc-grid' });
    list.forEach(function (s) {
      var x = st(s.state);
      var isBad = s.state !== 'up';
      var tip = [s.name + ' · ' + x.t + ' (' + s.state + ')',
        '응답 p95 ' + (s.response_ms == null ? '–' : fix(s.response_ms, 1) + ' ms'),
        '오류율 1분 ' + (s.error_rate_1m_pct == null ? '–' : fix(s.error_rate_1m_pct, 1) + ' %'),
        'CPU ' + (s.cpu_pct == null ? (s.no_limit ? 'limit 없음' : '–') : fix(s.cpu_pct, 0) + ' %') +
        ' · MEM ' + (s.mem_pct == null ? (s.no_limit ? 'limit 없음' : '–') : fix(s.mem_pct, 0) + ' %')];
      if (s.cause) tip.push('원인: ' + causeText(s.cause) + ' (' + s.cause + ')');
      if (s.since) tip.push('상태 시작 ' + tFull(ms(s.since)));
      var res = h('span', { class: 'row-what' },
        'CPU ', val(s.cpu_pct, '%', 0), '  MEM ', val(s.mem_pct, '%', 0));
      if (s.no_limit && s.cpu_pct == null) res = h('span', { class: 'row-what', text: 'limit 없음' });
      grid.append(h('button', {
        type: 'button', class: 'svc ' + x.c + (S.selSvc === s.name ? ' sel' : ''),
        'aria-pressed': S.selSvc === s.name ? 'true' : 'false', title: tip.join('\n'),
        onclick: function () { S.selSvc = s.name; S.pickedSvc = true; renderServices(); loadCharts(); }
      },
        h('div', { class: 'svc-name ellip', text: s.name }),
        h('div', { class: 'row-meta' },
          h('span', { class: 'row-what' },
            h('span', { class: 'k', text: '응답 ' }), val(s.response_ms, 'ms', s.response_ms != null && s.response_ms < 10 ? 1 : 0),
            h('span', { class: 'k', text: ' · 오류 ' }), val(s.error_rate_1m_pct, '%', 1))),
        h('div', { class: 'row-meta sub' },
          isBad && s.cause ? h('span', { class: 'row-what cause ellip', text: causeText(s.cause) }) : res,
          h('span', { class: 'row-when' }, badge(s.state)))));
    });
    el.append(grid);
  }

  /* ---------- incidents ---------- */

  function whyText(inc) {
    var e = inc.evidence || {};
    var bits = [];
    if (e.actual) bits.push(localize(e.actual));
    if (e.threshold) bits.push('임계값 ' + localize(e.threshold));
    return bits.join(' · ');
  }
  function whyRaw(inc) {
    var e = inc.evidence || {};
    return [e.rule, e.actual, e.threshold ? 'threshold ' + e.threshold : null].filter(Boolean).join(' · ');
  }

  function incRow(inc, child, onOpen) {
    var x = st(inc.severity);
    var isFresh = (S.fresh.get(inc.id) || 0) > Date.now();
    var openedMs = ms(inc.opened_at);
    var endMs = inc.open ? Date.now() : ms(inc.closed_at);
    var when = tHMS(openedMs);
    var last = isNaN(endMs) ? '–' : dur(endMs - openedMs);
    var recovered = inc.open ? '' : (inc.recovered_at ? tHMS(ms(inc.recovered_at)) : (inc.closed_at ? tHMS(ms(inc.closed_at)) : '–'));
    // A closed incident reads as recovered, but the severity it had stays next
    // to it in plain grey (no status colour: a red word beside "열린 장애
    // 없음" would contradict it).
    var stateCell = inc.open ? badge(inc.severity)
      : h('span', { class: 'state rec', title: '종료됨 · 당시 심각도 ' + x.t + ' (' + inc.severity + ')' }, icon('ok'),
        h('span', null, '복구됨', h('span', { class: 'sev', text: ' · ' + x.t })));
    var row = h('button', {
      type: 'button', 'data-id': inc.id,
      class: 'inc-row ' + (inc.open ? x.c : 'rec') + (child ? ' child' : '') + (inc.open ? '' : ' closed') + (isFresh ? ' fresh' : ''),
      title: [whyText(inc), whyRaw(inc)].filter(Boolean).join('\n'),
      onclick: function () { onOpen(inc); }
    },
      h('span', { class: 'c-state' }, stateCell),
      h('span', { class: 'tgt ellip', title: inc.target + ' · ' + kindText(inc.kind) }, inc.target,
        kindText(inc.kind) && kindText(inc.kind) !== causeText(inc.class) ? h('small', { text: kindText(inc.kind) }) : null,
        inc.pending ? h('small', { class: 'pending', title: '아직 DB에 기록하지 못했습니다', text: '저장 대기' }) : null),
      h('span', { class: 'ellip', title: inc.class ? causeText(inc.class) + ' (' + inc.class + ')' : null, text: causeText(inc.class) }),
      h('span', { class: 'when num', text: when }),
      h('span', { class: 'dur num', text: last }),
      h('span', { class: 'rec num', text: inc.open ? '진행 중' : recovered }),
      h('span', { class: 'why ellip', title: whyText(inc), text: whyText(inc) }),
      h('span', { class: 'go' }, icon('chevron')));
    row.setAttribute('aria-label', (inc.open ? x.t : '복구됨 · ' + x.t) + ' ' + inc.target + ' ' + kindText(inc.kind));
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
      h('span', { class: 'meta', text: '진행 중 ' + open + ' · 최근 1시간 복구 ' + closed + ' · 행을 누르면 판정 근거를 봅니다' })));

    var body = h('div', { class: 'inc-body' });
    if (!S.incidents.length) {
      body.append(S.loaded ? h('div', { class: 'inc-empty' },
        h('div', { class: 'state up' }, icon('ok'), h('span', { text: '열린 장애 없음' })),
        h('div', { class: 'muted', text: '최근 1시간 동안 기록된 장애가 없습니다' })) : emptyState());
      el.append(body);
      return;
    }
    body.append(h('div', { class: 'inc-head' },
      h('span', { text: '상태' }), h('span', { text: '대상' }), h('span', { text: '원인 분류' }),
      h('span', { text: '시작' }), h('span', { text: '지속' }), h('span', { text: '복구' }), h('span', { text: '판정 근거 (개시)' }), h('span')));
    // Closed incidents alone would read as if something were still wrong.
    if (!open) body.append(h('div', { class: 'inc-ok' }, h('span', { class: 'state up' }, icon('ok'), h('span', { text: '열린 장애 없음' })),
      h('span', { class: 'muted', text: '아래는 최근 1시간 안에 복구된 장애입니다' })));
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

    // Fit visible rows inside panel; remainder opens in drawer.
    var bottoms = rows.map(function (r) { return r.getBoundingClientRect().bottom; });
    var limit = body.getBoundingClientRect().bottom - 1;
    var hidden = 0;
    if (bottoms.length && bottoms[bottoms.length - 1] > limit) {
      var room = limit - 36; // the "more" strip takes the last line
      bottoms.forEach(function (b, i) {
        if (b > room) { rows[i].hidden = true; hidden++; }
      });
    }
    if (sep && rows[sepRow].hidden) sep.hidden = true;
    if (hidden) {
      body.append(h('div', { class: 'inc-more' },
        h('button', { type: 'button', onclick: openAllIncidents }, '외 ' + hidden + '건 더 보기', icon('chevron'))));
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

    // Show opening evidence separately from recovery_evidence (TASK-017).
    function evidenceRows(x) {
      return [
        ['규칙', x.rule ? ltext(x.rule) : null], ['기준', x.threshold ? ltext(x.threshold) : null], ['실제 값', x.actual ? ltext(x.actual) : null],
        ['근거 시각', x.result_at ? tFull(ms(x.result_at)) : null], ['비고', x.note ? ltext(x.note) : null]
      ];
    }
    var legacy = !inc.open && !inc.recovery_evidence && /recovery|D6 close/i.test(e.rule || '');
    body.append(sec(legacy ? '판정 근거 (예전 기록: 복구 근거만 남아 있음)' : '판정 근거 (개시)', kv(evidenceRows(e))));
    if (inc.recovery_evidence) {
      body.append(sec('복구 근거', h('div', null, kv(evidenceRows(inc.recovery_evidence)),
        inc.recovery_evidence.truncated ? h('div', { class: 'callout', text: '복구 근거가 저장 한도를 넘어 일부 줄였습니다.' }) : null)));
    }

    if (e.points && e.points.length) {
      var tb = h('table', { class: 'tbl' }, h('thead', null, h('tr', null,
        h('th', { text: '지점(Agent)' }), h('th', { text: '결과' }), h('th', { text: '연속' }), h('th', { text: '값' }), h('th', { text: '시각' }))));
      var tbody = h('tbody');
      var seenPt = {};
      e.points.filter(function (p) {
        var k = [p.agent, p.outcome, p.streak, p.value_ms, p.at].join('|');
        if (seenPt[k]) return false;
        seenPt[k] = true;
        return true;
      }).forEach(function (p) {
        tbody.append(h('tr', null,
          h('td', { class: 'nw', text: p.agent }), h('td', { title: p.outcome || null, text: outcomeText(p.outcome) }),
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
    if (e.truncated) body.append(h('div', { class: 'callout', text: '판정 근거(개시)가 저장 한도를 넘어 일부 줄였습니다.' }));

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

    var go = topoTarget(inc);
    if (go) {
      body.append(sec('토폴로지', h('div', null, h('button', { type: 'button', class: 'btn-primary', onclick: function () { closeDrawer(); showTopologyFor(go); } }, '토폴로지에서 구간 보기'))));
    }
    showDrawer((inc.open ? st(inc.severity).t : '복구됨 · ' + st(inc.severity).t) + ' · ' + inc.target, body);
  }

  // The service of an incident, if the topology draws it (never a node).
  function topoTarget(inc) {
    if (inc.kind === 'node' || !S.topo) return null;
    var found = (S.topo.nodes || []).some(function (n) { return n.name === inc.target; });
    return found ? inc.target : null;
  }
  function showTopologyFor(name) {
    S.topSel = name;
    S.topEdge = null;
    S.topScale = null;
    selectTab('topology');
  }

  function openAllIncidents() {
    var list = h('div', { class: 'dlist' });
    if (!S.incidents.length) list.append(h('p', { class: 'muted', text: '최근 1시간 동안 기록된 장애가 없습니다.' }));
    groupIncidents(S.incidents).forEach(function (r) {
      var row = incRow(r.inc, r.child, openIncident);
      row.classList.add('plain');
      list.append(row);
    });
    showDrawer('장애 기록 · 최근 1시간 ' + S.incidents.length + '건', list);
  }

  /* ---------- charts (ADR-009 D2: drawn directly in SVG) ---------- */

  // Distinguish series by line dash; colour is reserved for status/thresholds.
  var SERIES_META = {
    cpu: { label: 'CPU', cls: 's-cpu' },
    memory: { label: '메모리', cls: 's-memory' },
    disk: { label: '디스크', cls: 's-disk' },
    response_ms: { label: '응답 시간 p95', cls: 's-response_ms' }
  };
  function swatch(cls) {
    return sv('svg', { class: 'swatch', viewBox: '0 0 20 8', 'aria-hidden': 'true' },
      sv('line', { class: 's-line ' + cls, x1: 1, x2: 19, y1: 4, y2: 4 }));
  }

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
      var sw = swatch(m.cls);
      var found = resp && resp.series ? resp.series.filter(function (x) { return x.name === k && x.points && x.points.length; })[0] : null;
      var item = h('span', null, sw, m.label);
      if (found) {
        var lastPt = found.points[found.points.length - 1];
        item.title = '마지막 값 ' + fix(lastPt[1], found.unit === '%' ? 1 : 0) + ' ' + found.unit;
        silentFor = Math.max(silentFor, genMs - lastPt[0]);
      }
      legend.append(item);
    });
    // A series that stopped reporting is labelled as such, once: its last
    // value must not read as the current one.
    if (silentFor > STALE_MS) legend.append(h('span', { class: 'stale-note', text: '수집 중단 ' + dur(silentFor) }));
    el.append(h('div', { class: 'panel-h' },
      h('h2', { text: title }), h('span', { class: 'meta', title: targetLabel, text: targetLabel }),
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
      var waiting = !c.resp && !c.err && Date.now() - S.startedAt <= LOAD_LIMIT_MS;
      host.append(h('div', {
        class: 'nodata',
        title: c.err ? 'Hub가 /api/v1/metrics에 답하지 않았습니다 (' + c.err.message + ')' : waiting ? null : '선택한 대상의 최근 15분 시계열이 비어 있습니다'
      }, waiting ? '수신 중…' : c.err ? '데이터 없음(Hub 응답 없음)' : '데이터 없음(최근 15분 수집값 없음)'));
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
    var m = { l: 46, r: 14, t: 14, b: 26 };
    var iw = W - m.l - m.r, ih = H - m.t - m.b;
    var X = function (t) { return m.l + (t - x0) / (x1 - x0) * iw; };
    var Y = function (v) { return m.t + ih - Math.max(0, Math.min(v, y1)) / y1 * ih; };

    var svg = sv('svg', { viewBox: '0 0 ' + W + ' ' + H, width: W, height: H, role: 'img' });
    var i;
    for (i = 0; i <= 4; i++) {
      var yy = m.t + ih - ih * i / 4;
      svg.append(sv('line', { class: 'grid-line', x1: m.l, x2: W - m.r, y1: yy, y2: yy }));
      var lab = y1 * i / 4;
      svg.append(sv('text', { class: 'axis-label', x: m.l - 8, y: yy + 4, 'text-anchor': 'end' },
        (isPct ? Math.round(lab) : (lab >= 100 ? Math.round(lab) : +lab.toFixed(1))) + ''));
    }
    for (i = 0; i <= 5; i++) {
      var t = x0 + (x1 - x0) * i / 5;
      svg.append(sv('text', { class: 'axis-label', x: X(t), y: H - 6, 'text-anchor': i === 0 ? 'start' : i === 5 ? 'end' : 'middle' }, tHM(t)));
    }
    // Threshold lines (ADR-009 D4).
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
    // Shade gaps with no samples, merging overlapping spans across series.
    var rawSpans = [];
    series.forEach(function (s) {
      var rs = runs(s.points);
      for (var k = 1; k < rs.length; k++) rawSpans.push([rs[k - 1][rs[k - 1].length - 1][0], rs[k][0][0]]);
      var lastT = rs[rs.length - 1][rs[rs.length - 1].length - 1][0];
      if (x1 - lastT > STALE_MS) rawSpans.push([lastT, x1]);
    });
    rawSpans.sort(function (a, b) { return a[0] - b[0]; });
    var merged = [];
    rawSpans.forEach(function (sp) {
      var a = Math.max(sp[0], x0), b = Math.min(sp[1], x1);
      if (b <= a) return;
      if (merged.length && a <= merged[merged.length - 1][1]) {
        merged[merged.length - 1][1] = Math.max(merged[merged.length - 1][1], b);
      } else {
        merged.push([a, b]);
      }
    });
    merged.forEach(function (sp) {
      var xa = X(sp[0]), xb = X(sp[1]);
      svg.append(sv('rect', { class: 'stale', x: xa, y: m.t, width: Math.max(0, xb - xa), height: ih }));
      if (xb - xa > 70) svg.append(sv('text', { class: 'stale-label', x: (xa + xb) / 2, y: m.t + ih * 0.625 + 4, 'text-anchor': 'middle' }, '수집 중단'));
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
      var meta = SERIES_META[s.name] || { cls: 's-cpu', label: s.name };
      px = geo.X(p[0]);
      g.append(sv('circle', { class: 'hover-dot ' + meta.cls, cx: px, cy: geo.Y(p[1]), r: 3.5 }));
      rows.push({ label: meta.label, v: p[1], unit: s.unit, cls: meta.cls, t: p[0] });
    });
    if (!rows.length) { tip.hidden = true; return; }
    g.insertBefore(sv('line', { class: 'hover-line', x1: px, x2: px, y1: geo.m.t, y2: geo.m.t + geo.ih }), g.firstChild);
    clear(tip);
    tip.append(h('div', { class: 't', text: tHMS(rows[0].t) + ' KST' }));
    rows.forEach(function (r) {
      var sw = swatch(r.cls);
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
      backend('/api/v1/incidents?since=' + SINCE_INCIDENTS),
      // The graph is its own request and its failure does not blank the rest
      // of the screen: an older Hub without the route keeps the other panels.
      backend('/api/v1/topology').then(function (t) { S.topoErr = false; return t; }, function () { S.topoErr = true; return null; })
    ]).then(function (r) {
      S.summary = r[0]; S.nodes = r[1].nodes || []; S.services = r[2].services || []; S.incidents = r[3].incidents || [];
      if (r[4]) S.topo = r[4];
      trackFresh();
      S.connected = true; S.lastOk = Date.now();
      pickTargets();
      S.loaded = true; S.lastErr = '';
      renderKpis(); renderObserver(); renderBanners(); renderClock(); renderNodes(); renderServices(); renderIncidents();
      if (S.tab === 'topology') renderTopology();
      return loadCharts();
    });
  }

  function poll() {
    var started = Date.now();
    loadAll().catch(function (err) {
      if (S.connected) { S.connected = false; }
      S.lastErr = err && err.message ? err.message : String(err);
      // Keep the last screen; only the banner and the clock change.
      renderBanners(); renderClock(); renderObserver();
      if (!S.loaded) renderPlaceholders();
    }).then(function () {
      setTimeout(poll, Math.max(500, POLL_MS - (Date.now() - started)));
    });
  }

  // Panels before the first answer: "수신 중…", then the reason after 10 s.
  function renderPlaceholders() {
    renderKpis(); renderNodes(); renderServices(); renderIncidents();
    ['chart-res', 'chart-rt'].forEach(function (id) {
      renderChartPanel(id, id === 'chart-res' ? '노드 자원' : '응답 시간', '최근 15분', id === 'chart-res' ? ['cpu', 'memory', 'disk'] : ['response_ms'], null, S.lastErr ? new Error(S.lastErr) : null);
    });
  }

  function tickSecond() {
    renderClock();
    if (!S.loaded && Math.abs(Date.now() - S.startedAt - LOAD_LIMIT_MS) < 1000) { renderPlaceholders(); renderObserver(); }
    if (!S.connected) renderBanners();
    if (freshExpiring() && S.loaded && S.tab === 'overview') renderIncidents();
  }


  /* ---------- topology (TASK-014, ADR-009 D6, ADR-011 D2·D3) ----------
     A graph drawn by hand: no library. The layout is deterministic, so a
     reload puts every service where it was and two screenshots can be
     compared: external entry, then frontend, then what it calls, then what
     those call; inside a layer, by name. A service the metadata knows and no
     connection reaches stands in a last column of its own.

     What the lines say:
       solid           a connection was seen (conntrack), not a Probe
       red dotted      attempts that got no answer were seen on this Edge
       yellow dotted   a dependency is suspected (ADR-006 D3), nothing observed
       colour          the worse of the target's state and the Edge's failure
       width           open connections (3 levels)
       faded           idle, gone, or not seen for 5 minutes
       label           the Probe's TCP connect RTT p95 from the caller's node
                       Agent to the target: not the RTT of the real requests */

  var TOPO_STALE_MS = 5 * 60 * 1000;   // ADR-009 D6: faded after 5 minutes unseen
  // Spacing: leaves 64 apart (30 clear between boxes), columns at least 92
  // clear so the short RTT labels sit between boxes instead of on them.
  var NODE_W = 172, NODE_H = 34, COL_W = 340, MIN_GAP = 92, ROW_H = 64, PAD_X = 10, PAD_Y = 36, MIN_SCALE = 0.92;
  // "RTT 모두 표시" opens the columns up (MIN_GAP_ALL) so the labels have room.
  var MIN_GAP_ALL = 140;
  // Auto-fit stays >= MIN_SCALE (11px SVG text); manual zoom/전체 맞춤 can go down to ZOOM_MIN.
  var ZOOM_MIN = 0.4, ZOOM_MAX = 2.5, ZOOM_STEP = 1.25;
  var EDGE_STATE = {
    active: '활성', idle: '유휴 (10분 이상 활동 없음)', gone: '사라짐 (연결 항목이 없음)'
  };

  // Measure label width with the page font for column-gap placement.
  var measureCtx = null;
  function textWidth(str, px) {
    try {
      if (!measureCtx) measureCtx = document.createElement('canvas').getContext('2d');
      measureCtx.font = px + 'px ' + (getComputedStyle(document.body).fontFamily || 'sans-serif');
      return measureCtx.measureText(str).width;
    } catch (err) {
      return str.length * 7.3;
    }
  }

  function topoSvc(name) {
    for (var i = 0; i < S.services.length; i++) if (S.services[i].name === name) return S.services[i];
    return null;
  }

  // Colour classes by badness: a down target or a failing Edge is red.
  var COLOR_RANK = { unk: 0, up: 1, warn: 2, down: 3 };
  function targetColor(name) {
    var s = topoSvc(name);
    if (!s) return 'unk';
    if (s.state === 'up') return 'up';
    if (s.state === 'warn' || s.state === 'suspected') return 'warn';
    if (s.state === 'down' || s.state === 'unreachable') return 'down';
    return 'unk';
  }
  function edgeStyle(e) {
    var color = targetColor(e.to), dotted = false, kind = '';
    if (e.failed_attempts_1m > 0) { color = 'down'; dotted = true; kind = 'fail'; }
    else {
      // ADR-006 D3 suspects a dependency span when the caller reports
      // dependency_suspected and the target is not healthy. With nothing
      // observed on the Edge itself it is a candidate, drawn apart from a
      // failure so the four home-page Edges do not all turn red at once.
      var from = topoSvc(e.from);
      if (from && from.cause === 'dependency_suspected' && (color === 'down' || color === 'warn')) {
        color = 'warn'; dotted = true; kind = 'susp';
      }
    }
    return { color: color, dotted: dotted, kind: kind };
  }
  function edgeWidth(e) {
    if (e.active_conns >= 3 || e.new_conns_1m >= 5) return 3;
    return e.active_conns >= 1 ? 2 : 1.25;
  }
  function edgeFaded(e) {
    if (e.state === 'idle' || e.state === 'gone') return true;
    var t = ms(e.last_seen_at);
    return !isNaN(t) && Date.now() - t > TOPO_STALE_MS;
  }

  // Hide observer and system Edges until toggled (ADR-011 D6).
  function edgeShown(e) {
    return (S.topShowObs || !e.observer) && (S.topShowSys || !e.system);
  }
  function visibleEdges() {
    var t = S.topo;
    if (!t) return [];
    return (t.edges || []).filter(edgeShown);
  }

  // Non-normal Edge tag so state does not rely on colour alone.
  function edgeTag(sty) {
    if (sty.kind === 'fail') return '실패';
    if (sty.kind === 'susp') return '의심';
    if (sty.color === 'down') return 'DOWN';
    if (sty.color === 'warn') return 'WARN';
    return '';
  }

  // Layered DAG layout from entry points (longest path; cycles ignored).
  function layout(nodes, edges, availW) {
    var names = nodes.map(function (n) { return n.name; });
    var has = {};
    names.forEach(function (n) { has[n] = true; });
    var usable = edges.filter(function (e) { return has[e.from] && has[e.to] && e.from !== e.to; });
    var out = {}, incoming = {};
    usable.forEach(function (e, i) { (out[e.from] = out[e.from] || []).push(i); incoming[e.to] = true; });

    // Depth-first from the entry points, in a fixed order, to find the Edges
    // that point back at a service still being walked.
    var color = {}, back = {};
    function walk(u) {
      color[u] = 1;
      (out[u] || []).forEach(function (i) {
        var v = usable[i].to;
        if (color[v] === 1) back[i] = true;
        else if (!color[v]) walk(v);
      });
      color[u] = 2;
    }
    var roots = [];
    if (has.external) roots.push('external');
    if (has.frontend) roots.push('frontend');
    names.slice().sort().forEach(function (n) { if (!incoming[n] && roots.indexOf(n) < 0) roots.push(n); });
    roots.forEach(function (r) { if (!color[r]) walk(r); });
    names.slice().sort().forEach(function (n) { if (!color[n]) walk(n); });

    var dist = {};
    var entry = has.external && has.frontend ? 1 : 0;
    roots.forEach(function (r) {
      if (!out[r] && !incoming[r]) return;           // nothing touches it: placed last
      dist[r] = r === 'external' ? 0 : entry;
    });
    for (var guard = 0, changed = true; changed && guard <= usable.length + 1; guard++) {
      changed = false;
      usable.forEach(function (e, i) {
        if (back[i] || dist[e.from] == null) return;
        var d = dist[e.from] + 1;
        if (dist[e.to] == null || d > dist[e.to]) { dist[e.to] = d; changed = true; }
      });
    }
    var maxLayer = 0;
    names.forEach(function (n) { if (dist[n] != null && dist[n] > maxLayer) maxLayer = dist[n]; });
    var lonely = false;
    names.forEach(function (n) { if (dist[n] == null) { dist[n] = maxLayer + 1; lonely = true; } });
    var cols = (lonely ? maxLayer + 1 : maxLayer) + 1;

    // Spanning tree for branch layout; other Edges draw as faint secondary lines.
    var preds = {};
    usable.forEach(function (e, i) { if (!back[i]) (preds[e.to] = preds[e.to] || []).push(e.from); });
    var parent = {}, kids = {}, nkids = {};
    names.slice().sort(function (a, b) { return (dist[a] - dist[b]) || (a < b ? -1 : a > b ? 1 : 0); }).forEach(function (n) {
      var cands = (preds[n] || []).filter(function (m) { return dist[m] === dist[n] - 1; });
      if (!cands.length) return;
      cands.sort(function (a, b) { return ((nkids[a] || 0) - (nkids[b] || 0)) || (a < b ? -1 : a > b ? 1 : 0); });
      parent[n] = cands[0];
      nkids[cands[0]] = (nkids[cands[0]] || 0) + 1;
      (kids[cands[0]] = kids[cands[0]] || []).push(n);
    });
    Object.keys(kids).forEach(function (k) { kids[k].sort(); });
    var isolated = {};
    names.forEach(function (n) { if (lonely && dist[n] === cols - 1 && !preds[n] && !out[n]) isolated[n] = true; });
    var treeRoots = names.filter(function (n) { return !parent[n] && !isolated[n]; }).sort(function (a, b) {
      var ra = a === 'external' ? 0 : a === 'frontend' ? 1 : 2, rb = b === 'external' ? 0 : b === 'frontend' ? 1 : 2;
      return (ra - rb) || (a < b ? -1 : a > b ? 1 : 0);
    });
    var row = {}, next = 0;
    function place(n) {
      var ks = kids[n] || [];
      if (!ks.length) { row[n] = next++; return; }
      ks.forEach(place);
      row[n] = (row[ks[0]] + row[ks[ks.length - 1]]) / 2;
    }
    treeRoots.forEach(place);
    var iso = Object.keys(isolated).sort();
    iso.forEach(function (n, i) { row[n] = i; });
    var rows = Math.max(1, next, iso.length);
    var byLayer = [];
    for (var c = 0; c < cols; c++) byLayer.push([]);
    names.forEach(function (n) { byLayer[dist[n]].push(n); });

    // Keep at least MIN_GAP (or MIN_GAP_ALL) between columns for labels.
    var colW = COL_W, gap = S.topAllLabels ? MIN_GAP_ALL : MIN_GAP;
    if (availW && cols > 1) {
      var fit = (availW / MIN_SCALE - PAD_X * 2 - NODE_W) / (cols - 1);
      colW = Math.max(NODE_W + gap, Math.min(COL_W, fit));
    }
    var W = PAD_X * 2 + (cols - 1) * colW + NODE_W;
    var H = PAD_Y * 2 + (rows - 1) * ROW_H + NODE_H;
    var pos = {}, layerCy = [];
    byLayer.forEach(function (l, li) {
      layerCy[li] = [];
      l.forEach(function (n) {
        pos[n] = { x: PAD_X + li * colW, y: PAD_Y + row[n] * ROW_H, layer: li };
        layerCy[li].push(pos[n].y + NODE_H / 2);
      });
      layerCy[li].sort(function (a, b) { return a - b; });
    });
    return { pos: pos, W: Math.max(W, 520), H: Math.max(H, 220), cols: cols, lonely: lonely, colW: colW, layerCy: layerCy, parent: parent };
  }

  // Curve from caller right to target left (back/same-layer edges loop right).
  function bez(p0, p1, p2, p3, t) {
    var u = 1 - t;
    return u * u * u * p0 + 3 * u * u * t * p1 + 3 * u * t * t * p2 + t * t * t * p3;
  }
  // Smooth left-to-right branch with horizontal tangents at both ends.
  function hcurve(x1, y1, x2, y2) {
    var dx = (x2 - x1) / 2;
    return { d: 'C' + (x1 + dx) + ' ' + y1 + ' ' + (x2 - dx) + ' ' + y2 + ' ' + x2 + ' ' + y2, c: [x1, y1, x1 + dx, y1, x2 - dx, y2, x2, y2] };
  }
  function edgePath(a, b, L) {
    var x1 = a.x + NODE_W, y1 = a.y + NODE_H / 2, c1x, c1y, c2x, c2y, x2, y2;
    // An Edge that skips a layer does not cross the boxes in between: it
    // passes each skipped column through the free lane nearest its course.
    if (L && b.layer > a.layer + 1) {
      x2 = b.x; y2 = b.y + NODE_H / 2;
      var d = 'M' + x1 + ' ' + y1, cx = x1, cy = y1, last = null;
      for (var li = a.layer + 1; li < b.layer; li++) {
        var t = (li - a.layer) / (b.layer - a.layer);
        var want = y1 + (y2 - y1) * t, ys = L.layerCy[li] || [], lane = want;
        if (ys.length) {
          var lanes = [ys[0] - ROW_H / 2];
          ys.forEach(function (y) { lanes.push(y + ROW_H / 2); });
          lane = lanes.reduce(function (best, y) { return Math.abs(y - want) < Math.abs(best - want) ? y : best; }, lanes[0]);
        }
        var lx = PAD_X + li * L.colW, rx = lx + NODE_W;
        d += hcurve(cx, cy, lx, lane).d + 'L' + rx + ' ' + lane;
        cx = rx; cy = lane;
      }
      last = hcurve(cx, cy, x2, y2);
      d += last.d;
      var q = last.c;
      return { d: d, mx: bez(q[0], q[2], q[4], q[6], 0.5), my: bez(q[1], q[3], q[5], q[7], 0.5) };
    }
    if (b.layer > a.layer) {
      x2 = b.x; y2 = b.y + NODE_H / 2;
      var dx = (x2 - x1) / 2;
      c1x = x1 + dx; c1y = y1; c2x = x2 - dx; c2y = y2;
    } else {
      x2 = b.x + NODE_W; y2 = b.y + NODE_H / 2;
      var bulge = 54 + Math.abs(y1 - y2) * 0.15, cx = Math.max(x1, x2) + bulge;
      c1x = cx; c1y = y1; c2x = cx; c2y = y2;
    }
    return {
      d: 'M' + x1 + ' ' + y1 + 'C' + c1x + ' ' + c1y + ' ' + c2x + ' ' + c2y + ' ' + x2 + ' ' + y2,
      mx: bez(x1, c1x, c2x, x2, 0.55), my: bez(y1, c1y, c2y, y2, 0.55)
    };
  }

  // Middle cut: names that differ only at the tail stay apart.
  function clip(text, n) {
    if (text.length <= n) return text;
    var tail = (n - 1) >> 1;
    return text.slice(0, n - 1 - tail) + '…' + text.slice(text.length - tail);
  }

  function renderTopology() {
    var host = $('topo-svg'), side = $('topo-side'), band = $('topo-band');
    clear(host); clear(band);
    var t = S.topo;
    if (!t) {
      S.topView = null;
      host.append(h('div', { class: 'topo-empty' },
        h('strong', { text: S.topoErr ? '토폴로지를 불러오지 못했습니다' : '불러오는 중…' }),
        h('span', { class: 'muted', text: S.topoErr ? 'Hub가 /api/v1/topology에 답하지 않습니다.' : '' })));
      renderTopologySide();
      return;
    }
    if (t.collectors_stopped && t.collectors_stopped.length) {
      band.append(h('div', { class: 'banner', role: 'alert' },
        icon('info'),
        h('strong', { text: '수집 중단 ' + t.collectors_stopped.join(', ') }),
        h('span', { class: 'sub', text: ' · 이 노드의 conntrack 수집기가 30초 넘게 보고하지 않습니다. 이 노드에서 나가는 Edge는 갱신되지 않으며, "유휴(트래픽 없음)"와 다릅니다.' })));
    }
    var edges = visibleEdges();
    var inUse = {};
    edges.forEach(function (e) { inUse[e.from] = true; inUse[e.to] = true; });
    // With the observer's Edges hidden, a node only they reach is not drawn.
    var nodes = (t.nodes || []).filter(function (n) { return inUse[n.name] || n.meta_only; });
    var hiddenObs = 0, hiddenSys = 0;
    (t.edges || []).forEach(function (e) {
      if (edgeShown(e)) return;
      if (e.system && !S.topShowSys) hiddenSys++; else hiddenObs++;
    });
    $('topo-meta').textContent = nodes.length + '개 서비스 · Edge ' + edges.length + '개' +
      (hiddenObs ? ' (Observer ' + hiddenObs + '개 숨김)' : '') + (hiddenSys ? ' (시스템 ' + hiddenSys + '개 숨김)' : '');

    if (!nodes.length) {
      S.topView = null;
      host.append(h('div', { class: 'topo-empty' },
        h('strong', { text: '관측된 연결이 아직 없습니다' }),
        h('span', { class: 'muted', text: '수집기가 보낸 흐름이 들어오면 Edge가 생깁니다. 정적 목록은 없습니다.' })));
      renderTopologySide();
      return;
    }

    var L = layout(nodes, edges, host.clientWidth);
    var q = S.topQuery;
    var availW = host.clientWidth || L.W, availH = host.clientHeight || L.H;
    var fitScale = Math.min(1.15, availW / L.W, availH / L.H);
    var scale;
    if (S.topScale != null) scale = S.topScale;
    else if (S.topShowObs || S.topShowSys) scale = Math.max(MIN_SCALE, fitScale);
    else scale = Math.max(MIN_SCALE, Math.min(1.15, availW / L.W));
    S.topEff = scale;
    S.topFit = Math.max(ZOOM_MIN, fitScale);
    $('topo-zv').textContent = Math.round(scale * 100) + '%';
    var vw = availW / scale, vh = availH / scale;
    var vx, vy, cx, cy;
    if (S.topPan) {
      cx = S.topPan.x; cy = S.topPan.y;
      vx = cx - vw / 2; vy = cy - vh / 2;
    } else {
      vx = vw >= L.W ? (L.W - vw) / 2 : 0;
      vy = vh >= L.H ? (L.H - vh) / 2 : 0;
      cx = vx + vw / 2; cy = vy + vh / 2;
    }
    var svg = sv('svg', { viewBox: vx + ' ' + vy + ' ' + vw + ' ' + vh, width: availW, height: availH,
      role: 'img', 'aria-label': '서비스 호출 그래프' });
    S.topView = { cx: cx, cy: cy, vw: vw, vh: vh, scale: scale, svg: svg };
    var defs = sv('defs');
    ['up', 'warn', 'down', 'unk', 'idle'].forEach(function (c) {
      defs.append(sv('marker', { id: 'arr-' + c, viewBox: '0 0 10 10', refX: 9, refY: 5, markerWidth: 5, markerHeight: 5, markerUnits: 'userSpaceOnUse', orient: 'auto-start-reverse' },
        sv('path', { d: 'M0 0L10 5L0 10z', class: 'arrow ' + c })));
    });
    svg.append(defs);

    var neighbours = null;
    if (S.topSel) {
      neighbours = {};
      neighbours[S.topSel] = true;
      edges.forEach(function (e) {
        if (e.from === S.topSel) neighbours[e.to] = true;
        if (e.to === S.topSel) neighbours[e.from] = true;
      });
    }

    // Edges first, so the nodes sit on top of them.
    var gE = sv('g', { class: 'edges' });
    var labels = sv('g', { class: 'labels' });
    var edgeItems = [];
    topoItems = edgeItems;
    // Secondary calls first (underneath), branches of the tree on top.
    var isTree = function (e) { return L.parent[e.to] === e.from; };
    edges.slice().sort(function (x, y) { return (isTree(x) ? 1 : 0) - (isTree(y) ? 1 : 0); }).forEach(function (e) {
      var a = L.pos[e.from], b = L.pos[e.to];
      if (!a || !b) return;
      var sty = edgeStyle(e), p = edgePath(a, b, L);
      var incident = S.topSel && (e.from === S.topSel || e.to === S.topSel);
      var picked = S.topEdge && S.topEdge.from === e.from && S.topEdge.to === e.to;
      var problem = sty.color !== 'up' || sty.dotted || e.probe_timeout;
      var aux = !isTree(e);
      var cls = 'edge c-' + sty.color + (aux ? ' aux' : ' branch') + (sty.dotted ? ' dotted' : '') + (sty.kind ? ' ' + sty.kind : '') +
        (edgeFaded(e) ? ' faded' : '') + (S.topSel ? (incident ? ' hl' : ' dim') : '') + (picked ? ' picked' : '') +
        (e.observer ? ' observer' : '');
      // A dotted line at the thinnest width would all but vanish, and a failure is
      // the thing the screen must not lose.
      var sw = sty.dotted ? Math.max(2, edgeWidth(e)) : (aux && !problem ? 1 : edgeWidth(e));
      var path = sv('path', { class: cls, d: p.d, 'stroke-width': sw, 'marker-end': 'url(#arr-' + (edgeFaded(e) ? 'idle' : sty.color) + ')' });
      var hit = sv('path', { class: 'edge-hit', d: p.d });
      var g = sv('g', { class: 'edge-g', tabindex: '0', role: 'button',
        'aria-label': e.from + ' → ' + e.to + ' Edge 상세' }, path, hit);
      var tip = sv('title', null, '');
      g.append(tip);
      var pick = function () { S.topEdge = e; S.topSel = null; renderTopology(); };
      g.addEventListener('click', pick);
      g.addEventListener('keydown', function (ev) { if (ev.key === 'Enter' || ev.key === ' ') { ev.preventDefault(); pick(); } });
      gE.append(g);

      // Short label on the line (the legend says what it is); the full
      // wording is the tooltip. A label is always shown when the Edge has a
      // problem or is picked; the others appear while the cursor is on the
      // line or on one of its two services (or with "RTT 모두 표시").
      var txt = null, full = null;
      if (e.rtt_ms != null) { txt = 'p95 ' + fix(e.rtt_ms, e.rtt_ms < 10 ? 1 : 0) + 'ms·probe'; full = 'Probe TCP 연결 RTT p95 ' + fix(e.rtt_ms, 1) + ' ms (' + e.from + ' 노드 Agent → ' + e.to + ')'; }
      else if (e.probe_timeout) { txt = '시간 초과·probe'; full = 'Probe 시간 초과 (' + e.from + ' → ' + e.to + ')'; }
      // An Edge with a problem always says so in words, with or without a probe value.
      var tag = edgeFaded(e) ? '' : edgeTag(sty);
      if (tag) full = (full ? full + ' · ' : '') + '선 상태: ' + tag;
      var lines = [];
      if (tag) lines.push(tag);
      if (txt) lines.push(txt);
      tip.textContent = e.from + ' → ' + e.to + (full ? '\n' + full : '');
      var item = { e: e, g: g, path: path, key: e.from + '\u0000' + e.to, label: null };
      if (lines.length) {
        var tw = 0;
        lines.forEach(function (l) { tw = Math.max(tw, textWidth(l, 12)); });
        var always = problem || picked || incident;
        // A line of its own for the word that says what is wrong keeps the
        // label as narrow as the value, which has to fit the gap between two
        // columns of services.
        item.spec = { w: Math.ceil(tw) + 10, h: lines.length * 16 + 4, lines: lines, tagged: !!tag, full: full, always: always,
          cls: 'elabel' + (always ? '' : ' opt') + (e.probe_timeout ? ' bad' : '') + (tag === 'DOWN' || tag === '실패' ? ' c-down' : (tag ? ' c-warn' : '')) + (edgeFaded(e) ? ' faded' : '') + (S.topSel && !incident ? ' dim' : '') };
      }
      g.addEventListener('mouseenter', function () { S.topHover = { edge: item.key }; applyHover(); });
      g.addEventListener('mouseleave', function () { S.topHover = null; applyHover(); });
      g.addEventListener('focus', function () { S.topHover = { edge: item.key }; applyHover(); });
      g.addEventListener('blur', function () { S.topHover = null; applyHover(); });
      edgeItems.push(item);
    });
    svg.append(gE);
    svg.append(labels);

    var gN = sv('g', { class: 'tnodes' });
    nodes.forEach(function (n) {
      var pos = L.pos[n.name];
      if (!pos) return;
      var x = st(n.state);
      var isExt = n.name === 'external';
      var dim = (neighbours && !neighbours[n.name]) || (q && n.name.toLowerCase().indexOf(q) < 0);
      var match = q && n.name.toLowerCase().indexOf(q) >= 0;
      var cls = 'tnode ' + (isExt ? 'ext' : x.c) + (n.meta_only ? ' meta' : '') + (dim ? ' dim' : '') +
        (match ? ' match' : '') + (S.topSel === n.name ? ' sel' : '');
      var g = sv('g', { class: cls, transform: 'translate(' + pos.x + ' ' + pos.y + ')', tabindex: '0', role: 'button',
        'aria-label': n.name + (n.state ? ' ' + x.t : '') + (n.meta_only ? ' 관측된 연결 없음' : '') },
        sv('rect', { width: NODE_W, height: NODE_H, rx: NODE_H / 2 }),
        (function () {
          var ic = icon(isExt ? 'entry' : x.i, 'glyph');
          ic.setAttribute('x', 8); ic.setAttribute('y', (NODE_H - 14) / 2);
          ic.setAttribute('width', 14); ic.setAttribute('height', 14);
          return ic;
        })(),
        sv('text', { class: 'name', x: 28, y: NODE_H / 2 + 4 }, clip(n.name, 21)),
        sv('title', null, n.name));
      var pick = function () { S.topSel = S.topSel === n.name ? null : n.name; S.topEdge = null; renderTopology(); };
      g.addEventListener('click', pick);
      g.addEventListener('keydown', function (ev) { if (ev.key === 'Enter' || ev.key === ' ') { ev.preventDefault(); pick(); } });
      g.addEventListener('mouseenter', function () { S.topHover = { node: n.name }; applyHover(); });
      g.addEventListener('mouseleave', function () { S.topHover = null; applyHover(); });
      gN.append(g);
    });
    svg.append(gN);
    if (L.lonely) {
      svg.append(sv('text', { class: 'colnote', x: PAD_X + (L.cols - 1) * L.colW, y: 16 }, '관측된 연결 없음'));
    }
    host.append(svg);
    host.classList.toggle('all-labels', !!S.topAllLabels);
    // Labels are placed after the SVG is in the page, so each can be put on
    // a point of its own line (getPointAtLength), never beside it.
    placeOnPaths(edgeItems, nodes.map(function (n) { return L.pos[n.name]; }).filter(Boolean), S.topAllLabels).forEach(function (it) {
      var lb = it.at;
      it.label = sv('g', { class: it.spec.cls },
        sv('title', null, it.spec.full),
        sv('rect', { x: lb.x - it.spec.w / 2, y: lb.y - it.spec.h / 2, width: it.spec.w, height: it.spec.h, rx: 4 }));
      it.spec.lines.forEach(function (line, li) {
        it.label.append(sv('text', { class: it.spec.tagged && li === 0 ? 'tag' : null, x: lb.x, y: lb.y - it.spec.h / 2 + 14 + li * 16, 'text-anchor': 'middle' }, line));
      });
      labels.append(it.label);
    });
    applyHover();
    renderTopologySide();
  }

  // Hovering a line, or a service, lifts its lines and shows their labels;
  // everything else steps back. Kept in S so a 5-second refresh does not
  // drop it from under the cursor.
  var topoItems = [];
  function applyHover() {
    var hv = S.topHover, host = $('topo-svg');
    var edgesG = host.querySelector('.edges');
    if (!edgesG) return;
    edgesG.classList.toggle('focusing', !!hv);
    var labG = host.querySelector('.labels');
    if (labG) labG.classList.toggle('focusing', !!hv);
    topoItems.forEach(function (it) {
      var on = !!hv && (hv.edge ? hv.edge === it.key : (it.e.from === hv.node || it.e.to === hv.node));
      it.g.classList.toggle('rel', on);
      if (it.label) it.label.classList.toggle('on', on);
    });
  }

  function placeOnPaths(items, boxes, strict) {
    var M = 2, rects = boxes.map(function (b) { return { x: b.x - M, y: b.y - M, w: NODE_W + 2 * M, h: NODE_H + 2 * M }; });
    function hits(r) {
      for (var i = 0; i < rects.length; i++) {
        var o = rects[i];
        if (r.x < o.x + o.w && r.x + r.w > o.x && r.y < o.y + o.h && r.y + r.h > o.y) return true;
      }
      return false;
    }
    var ts = [0.5, 0.42, 0.58, 0.34, 0.66, 0.26, 0.74, 0.18, 0.82];
    var withLabel = items.filter(function (it) { return it.spec; });
    // Labels always on screen claim their spot first.
    withLabel.sort(function (a, b) { return (b.spec.always ? 1 : 0) - (a.spec.always ? 1 : 0); });
    withLabel.forEach(function (it) {
      var len = 0;
      try { len = it.path.getTotalLength(); } catch (err) { len = 0; }
      var at = null, first = null;
      for (var k = 0; k < ts.length; k++) {
        var pt = len ? it.path.getPointAtLength(len * ts[k]) : { x: 0, y: 0 };
        if (!first) first = pt;
        var r = { x: pt.x - it.spec.w / 2 - M, y: pt.y - it.spec.h / 2 - M, w: it.spec.w + 2 * M, h: it.spec.h + 2 * M };
        if (!hits(r)) { at = pt; rects.push(r); break; }
      }
      // No free spot: with "RTT 모두 표시" the label is not drawn over a
      // service at all (the line's tooltip still has the text); otherwise it is
      // only on screen while the cursor is on its line.
      it.at = at || (strict ? null : first);
    });
    return withLabel.filter(function (it) { return it.at; });
  }


  function edgeRow(e, dir) {
    var sty = edgeStyle(e);
    return h('button', { type: 'button', class: 'erow c-' + sty.color, onclick: function () { S.topEdge = e; S.topSel = null; renderTopology(); } },
      h('span', { class: 'erow-n ellip', title: dir === 'in' ? e.from : e.to, text: dir === 'in' ? e.from : e.to }),
      h('span', { class: 'erow-s', text: (EDGE_STATE[e.state] || e.state || '').split(' ')[0] }),
      h('span', { class: 'num', text: e.failed_attempts_1m > 0 ? '실패 ' + e.failed_attempts_1m : '새 ' + e.new_conns_1m }));
  }

  function setFold(v) {
    S.topFold = !!v;
    document.querySelector('.topo-grid').classList.toggle('fold', S.topFold);
    S.topScale = null;
    S.topPan = null;
    renderTopology();
  }
  function foldBtn() {
    return h('button', { type: 'button', class: 'zbtn fold-btn', 'aria-label': '상세 패널 접기', onclick: function () { setFold(true); } }, '접기');
  }

  function renderTopologySide() {
    var side = $('topo-side');
    clear(side);
    var t = S.topo;
    if (S.topEdge && t) {
      var cur = null;
      (t.edges || []).forEach(function (e) { if (e.from === S.topEdge.from && e.to === S.topEdge.to) cur = e; });
      if (cur) { renderEdgeSide(side, cur); return; }
      S.topEdge = null;
    }
    if (S.topSel && t) { renderNodeSide(side, S.topSel); return; }
    side.append(h('div', { class: 'panel-h' }, h('h2', { text: '상세' }), h('span', { class: 'sp' }), foldBtn()),
      h('div', { class: 'side-b' },
        h('p', { class: 'muted', text: '서비스(상자)를 누르면 상태와 근거, 들어오고 나가는 경로가 강조됩니다. 선을 누르면 그 Edge의 관측 정보를 봅니다.' }),
        h('p', { class: 'muted', text: '이 그래프는 정적 목록이 아니라 노드의 conntrack에서 본 실제 연결로 만들어집니다.' })));
  }

  function renderEdgeSide(side, e) {
    var sty = edgeStyle(e);
    var seen = ms(e.last_seen_at), active = ms(e.last_activity_at);
    var note = sty.kind === 'fail' ? '응답 없는 시도가 관측됐습니다(연속 두 덤프 동안 응답이 없거나, 응답 없이 사라진 연결).'
      : sty.kind === 'susp' ? '이 Edge에서 실패가 관측된 것은 아닙니다. 호출자의 "의존 구간 의심"(ADR-006 D3)과 대상 서비스 상태로 후보로만 표시합니다.' : null;
    side.append(
      h('div', { class: 'panel-h' }, h('h2', { class: 'ellip', text: e.from + ' → ' + e.to }),
        h('span', { class: 'sp' }), foldBtn(), h('button', { type: 'button', class: 'x', 'aria-label': '선택 해제', onclick: function () { S.topEdge = null; renderTopology(); } }, icon('close'))),
      h('div', { class: 'side-b' },
        note ? h('div', { class: 'callout', text: note }) : null,
        sec('관측 (conntrack)', kv([
          ['상태', EDGE_STATE[e.state] || e.state],
          ['출처', '관측 — 실제 연결을 봄'],
          ['경유 Service', e.via_service],
          ['마지막 관측', isNaN(seen) ? null : tFull(seen) + ' (' + ago(e.last_seen_at) + ')'],
          // The time the state is judged from: idle is ten minutes after it. The
          // last sighting moves with every dump, so it says nothing about activity.
          ['마지막 활동', isNaN(active) ? null : tHMS(active) + ' KST (' + ago(e.last_activity_at) + ')'],
          ['새 연결 (1분)', String(e.new_conns_1m)],
          ['열린 연결', String(e.active_conns)],
          ['응답 없는 시도 (1분)', String(e.failed_attempts_1m)],
          ['Observer 발', e.observer ? '예 — 관측자 자신의 호출' : null]
        ])),
        sec('능동 Probe', kv([
          ['TCP 연결 RTT p95', e.rtt_ms != null ? fix(e.rtt_ms, 1) + ' ms' : (e.probe_timeout ? null : '값 없음')],
          ['최근 Probe', e.probe_timeout ? '시간 초과' : (e.rtt_ms != null ? '정상' : null)]
        ])),
        h('p', { class: 'muted small', text: 'Probe 값은 호출자가 있는 노드의 Agent가 대상 Service로 연 TCP 연결의 RTT입니다. 호출자 Pod가 보낸 실제 요청의 응답 시간이 아닙니다.' })));
  }

  function renderNodeSide(side, name) {
    var t = S.topo, svc = topoSvc(name), edges = (t && t.edges) || [];
    var node = null;
    ((t && t.nodes) || []).forEach(function (n) { if (n.name === name) node = n; });
    var ins = edges.filter(function (e) { return e.to === name && edgeShown(e); });
    var outs = edges.filter(function (e) { return e.from === name && edgeShown(e); });
    var incident = null;
    S.incidents.forEach(function (i) { if (i.open && i.target === name && !incident) incident = i; });
    var ev = (incident && incident.evidence) || {};
    side.append(
      h('div', { class: 'panel-h' }, h('h2', { class: 'ellip', title: name, text: name }), h('span', { class: 'sp' }),
        foldBtn(), h('button', { type: 'button', class: 'x', 'aria-label': '선택 해제', onclick: function () { S.topSel = null; renderTopology(); } }, icon('close'))),
      h('div', { class: 'side-b' },
        sec('서비스 상태', svc ? kv([
          ['상태', badge(svc.state)],
          ['원인', svc.cause ? causeText(svc.cause) : null],
          ['응답 p95', svc.response_ms != null ? fix(svc.response_ms, 0) + ' ms' : null],
          ['오류율 (1분)', svc.error_rate_1m_pct != null ? fix(svc.error_rate_1m_pct, 1) + ' %' : null],
          ['근거', incident ? (ev.rule || '') : null],
          ['실제 값', incident ? ev.actual : null]
        ]) : h('p', { class: 'muted', text: name === 'external' ? '클러스터 밖에서 NodePort로 들어오는 연결의 진입점입니다.' : '이 이름의 서비스 상태는 판정 대상이 아닙니다.' })),
        node && node.meta_only ? h('div', { class: 'callout', text: '메타데이터상 존재하지만 관측된 연결이 없습니다.' }) : null,
        sec('들어오는 경로 (' + ins.length + ')', ins.length ? h('div', { class: 'elist' }, ins.map(function (e) { return edgeRow(e, 'in'); })) : h('p', { class: 'muted', text: '없음' })),
        sec('나가는 경로 (' + outs.length + ')', outs.length ? h('div', { class: 'elist' }, outs.map(function (e) { return edgeRow(e, 'out'); })) : h('p', { class: 'muted', text: '없음' }))));
  }

  // Side pane width stored in CSS --side-w so 5s refreshes preserve it.
  var SIDE_MIN = 256;
  function setupSideResize() {
    var grid = document.querySelector('.topo-grid'), handle = $('topo-resize'), side = $('topo-side');
    var raf = 0;
    function setW(w) {
      var max = Math.max(SIDE_MIN, Math.floor(grid.clientWidth / 2));
      grid.style.setProperty('--side-w', Math.max(SIDE_MIN, Math.min(max, Math.round(w))) + 'px');
    }
    function reset() { grid.style.removeProperty('--side-w'); redraw(); }
    function redraw() {
      if (raf) return;
      raf = requestAnimationFrame(function () { raf = 0; if (S.tab === 'topology' && S.topo) renderTopology(); });
    }
    handle.addEventListener('pointerdown', function (ev) {
      handle.setPointerCapture(ev.pointerId);
      handle.classList.add('drag');
      ev.preventDefault();
    });
    handle.addEventListener('pointermove', function (ev) {
      if (!handle.hasPointerCapture(ev.pointerId)) return;
      // the handle sits in the middle of the 16px gap between the two panes
      setW(grid.getBoundingClientRect().right - ev.clientX - 8);
      redraw();
    });
    function end(ev) {
      handle.classList.remove('drag');
      if (handle.hasPointerCapture(ev.pointerId)) handle.releasePointerCapture(ev.pointerId);
      redraw();
    }
    handle.addEventListener('pointerup', end);
    handle.addEventListener('pointercancel', end);
    handle.addEventListener('dblclick', reset);
    handle.addEventListener('keydown', function (ev) {
      var w = side.getBoundingClientRect().width;
      if (ev.key === 'ArrowLeft') setW(w + 24);
      else if (ev.key === 'ArrowRight') setW(w - 24);
      else if (ev.key === 'Home') { reset(); ev.preventDefault(); return; }
      else return;
      ev.preventDefault();
      redraw();
    });
    window.addEventListener('resize', function () {
      if (grid.style.getPropertyValue('--side-w')) setW(side.getBoundingClientRect().width);
    });
  }

  function buildTopologyLegend() {
    var el = $('topo-legend');
    function line(cls, label) { return h('span', { class: 'lg' }, h('i', { class: 'lg-line ' + cls }), label); }
    el.append(
      h('div', { class: 'lg-row' },
        h('b', { text: '선' }),
        line('solid c-up', '진한 회색 실선: 정상, 연결을 실제로 관측'),
        line('solid c-warn', '노란 실선: 대상 지연·WARN'),
        line('solid c-down', '빨간 실선: 대상 DOWN·도달 불가'),
        line('dotted c-down', '빨간 점선: 응답 없는 시도 관측(실패)'),
        line('dotted c-warn', '노란 점선: 의존 구간 의심(후보, 관측 근거 없음)')),
      h('div', { class: 'lg-row' },
        h('b', { text: '약함' }),
        line('idle', '연한 회색 짧은 점선: 유휴·사라짐·5분 이상 미관측'),
        h('span', { class: 'lg' }, h('i', { class: 'lg-box' }), '연한 점선 상자: 관측된 연결 없음(메타데이터·Probe만)'),
        h('b', { text: '굵기' }),
        line('w1', '유휴'), line('w2', '연결 1~2'), line('w3', '연결 3+ 또는 새 연결 많음')),
      h('div', { class: 'lg-row' },
        h('b', { text: '색' }),
        h('span', { class: 'lg-note', text: '상자 테두리: 초록 정상 · 노랑 지연·의심 · 빨강 DOWN·도달 불가. 색만으로 읽지 않도록 문제 있는 선에는 DOWN·WARN·실패·의심 글자가 붙습니다.' })),
      h('div', { class: 'lg-row lg-warn' },
        h('b', { text: '라벨' }),
        h('span', { text: '"p95 …ms·probe" = Probe TCP 연결 RTT p95(호출자 노드의 Agent → 대상 Service, 실제 요청 RTT 아님) · "시간 초과" = Probe 무응답. 정상 Edge의 라벨은 선이나 서비스에 커서를 올리거나 "RTT 모두 표시"를 켜면 보입니다.' })));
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
    if (name === 'topology') renderTopology();
  }

  function setupTopoPan(zoomTo) {
    var host = $('topo-svg'), down = null, moved = false, suppressClick = false;
    function setView(ncx, ncy) {
      var v = S.topView;
      S.topPan = { x: ncx, y: ncy };
      v.cx = ncx; v.cy = ncy;
      v.svg.setAttribute('viewBox', (ncx - v.vw / 2) + ' ' + (ncy - v.vh / 2) + ' ' + v.vw + ' ' + v.vh);
    }
    host.addEventListener('pointerdown', function (ev) {
      if (ev.button !== 0 || !S.topView) return;
      down = { id: ev.pointerId, x: ev.clientX, y: ev.clientY, cx: S.topView.cx, cy: S.topView.cy, scale: S.topView.scale };
      moved = false;
    });
    host.addEventListener('pointermove', function (ev) {
      if (!down || ev.pointerId !== down.id || !S.topView) return;
      var dx = ev.clientX - down.x, dy = ev.clientY - down.y;
      if (!moved) {
        if (dx * dx + dy * dy < 16) return;
        moved = true;
        host.setPointerCapture(ev.pointerId);
        host.classList.add('panning');
      }
      setView(down.cx - dx / down.scale, down.cy - dy / down.scale);
    });
    function end(ev) {
      if (!down || ev.pointerId !== down.id) return;
      if (moved) {
        suppressClick = true;
        setTimeout(function () { suppressClick = false; }, 0);
        host.classList.remove('panning');
        if (host.hasPointerCapture(ev.pointerId)) host.releasePointerCapture(ev.pointerId);
      }
      down = null; moved = false;
    }
    host.addEventListener('pointerup', end);
    host.addEventListener('pointercancel', end);
    host.addEventListener('click', function (ev) {
      if (suppressClick) { ev.stopPropagation(); ev.preventDefault(); suppressClick = false; }
    }, true);
    host.addEventListener('wheel', function (ev) {
      if (!S.topView) return;
      if (ev.ctrlKey || ev.metaKey) {
        ev.preventDefault();
        S.topPan = { x: S.topView.cx, y: S.topView.cy };
        zoomTo(S.topEff * Math.exp(-ev.deltaY * 0.008));
      } else if (window.innerWidth >= 1100) {
        ev.preventDefault();
        setView(S.topView.cx + ev.deltaX / S.topView.scale, S.topView.cy + ev.deltaY / S.topView.scale);
      }
    }, { passive: false });
  }

  function start() {
    document.querySelectorAll('.tab').forEach(function (b) {
      b.addEventListener('click', function () { selectTab(b.getAttribute('data-tab')); });
    });
    buildTopologyLegend();
    setupSideResize();
    function zoomTo(v) { S.topScale = Math.max(ZOOM_MIN, Math.min(ZOOM_MAX, v)); renderTopology(); }
    setupTopoPan(zoomTo);
    $('topo-q').addEventListener('input', function (ev) { S.topQuery = ev.target.value.trim().toLowerCase(); renderTopology(); });
    $('topo-obs').addEventListener('change', function (ev) { S.topShowObs = ev.target.checked; S.topScale = null; S.topPan = null; renderTopology(); });
    $('topo-sys').addEventListener('change', function (ev) { S.topShowSys = ev.target.checked; S.topScale = null; S.topPan = null; renderTopology(); });
    $('topo-unfold').addEventListener('click', function () { setFold(false); });
    $('topo-lg').addEventListener('change', function (ev) { $('topo-legend').hidden = !ev.target.checked; S.topScale = null; S.topPan = null; renderTopology(); });
    $('topo-zm').addEventListener('click', function () { zoomTo(S.topEff / ZOOM_STEP); });
    $('topo-zp').addEventListener('click', function () { zoomTo(S.topEff * ZOOM_STEP); });
    $('topo-zf').addEventListener('click', function () { S.topPan = null; zoomTo(S.topFit); });
    $('topo-rtt').addEventListener('change', function (ev) { S.topAllLabels = ev.target.checked; S.topScale = null; S.topPan = null; renderTopology(); });
    $('drawer-close').append(icon('close'));
    $('drawer-close').addEventListener('click', closeDrawer);
    $('all-incidents').addEventListener('click', openAllIncidents);
    $('backdrop').addEventListener('click', closeDrawer);
    document.addEventListener('keydown', function (ev) { if (ev.key === 'Escape' && !$('drawer').hidden) closeDrawer(); });

    var rt;
    window.addEventListener('resize', function () {
      clearTimeout(rt);
      rt = setTimeout(function () {
        redrawCharts();
        if (S.loaded && S.tab === 'overview') renderIncidents();
        if (S.loaded && S.tab === 'topology') renderTopology();
      }, 120);
    });
    if (window.ResizeObserver) {
      new ResizeObserver(function () { clearTimeout(rt); rt = setTimeout(redrawCharts, 80); }).observe(document.querySelector('.side'));
    }
    setInterval(tickSecond, 1000);
    renderClock();
    renderPlaceholders();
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
    var q = ASSET_V ? '?v=' + encodeURIComponent(ASSET_V) : '';
    loadScript('mock-data.js' + q).then(function () { return loadScript('mock.js' + q); }).then(function () {
      backend = window.ObserverMock.create(mockName);
      start();
    }).catch(function (e) { document.body.textContent = String(e); });
  } else {
    backend = realBackend;
    start();
  }
})();
