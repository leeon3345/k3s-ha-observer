/* Mock backend for the design mock-up (TASK-010 Scope 1, ADR-009 V2).
   It answers the same paths as the Hub's /api/v1 so the real screen code runs
   unchanged on mock data. Open index.html from a file, or add ?mock=<name> to
   the dashboard URL. Scenarios:
     normal    all up, no open incident
     incident  a node unreachable with its services down, plus warn incidents
     grace     normal, with the observer in its post-restart grace period
     arrive    normal, then a new incident opens after 10 seconds (the highlight)
     offline   normal for a few seconds, then every request fails
   Loaded only in mock mode; a real dashboard never requests this file. */
(function () {
  'use strict';

  var D = window.OBSERVER_MOCK_DATA;
  var ISO = /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ$/;
  var BASE = Date.parse(D.base);
  var STEP = 5000;
  var WINDOW_MS = 15 * 60 * 1000;

  // Move every timestamp string in v by delta milliseconds.
  function shift(v, delta) {
    if (typeof v === 'string') return ISO.test(v) ? new Date(Date.parse(v) + delta).toISOString() : v;
    if (Array.isArray(v)) return v.map(function (x) { return shift(x, delta); });
    if (v && typeof v === 'object') {
      var o = {};
      Object.keys(v).forEach(function (k) { o[k] = shift(v[k], delta); });
      return o;
    }
    return v;
  }

  // A small seeded generator, so a target draws the same curve on every poll.
  function rng(seed) {
    var a = 0;
    for (var i = 0; i < seed.length; i++) a = (a * 31 + seed.charCodeAt(i)) | 0;
    return function () {
      a |= 0; a = a + 0x6D2B79F5 | 0;
      var t = Math.imul(a ^ a >>> 15, 1 | a);
      t = t + Math.imul(t ^ t >>> 7, 61 | t) ^ t;
      return ((t ^ t >>> 14) >>> 0) / 4294967296;
    };
  }
  function r1(v) { return Math.round(v * 10) / 10; }

  function times(endMs) {
    var n = Math.floor(WINDOW_MS / STEP);
    var out = [];
    for (var i = 0; i < n; i++) out.push(endMs - (n - 1 - i) * STEP);
    return out;
  }

  // A curve that climbs from start to end with a wave and some noise on it.
  function curve(rand, ts, start, end, amp, noise) {
    var n = ts.length, phase = rand() * 6;
    return ts.map(function (t, i) {
      var k = Math.pow(i / (n - 1), 1.4);
      return Math.max(0, start + (end - start) * k + Math.sin(i / 9 + phase) * amp + (rand() - 0.5) * noise);
    });
  }

  function nodeSeries(n, now, clockWarn) {
    var rand = rng('node:' + n.name);
    var end = n.last_heartbeat_at && n.state === 'unreachable' ? Date.parse(n.last_heartbeat_at) : now;
    var ts = times(end);
    function mk(name, v, drift, amp) {
      var e = v == null ? 30 : v;
      var vals = curve(rand, ts, Math.max(3, e - drift), e, amp, amp);
      return {
        name: name, unit: '%',
        points: ts.map(function (t, i) { return [t, r1(Math.min(100, vals[i]))]; }),
        thresholds: [{ label: 'WARN 85%', value: 85, level: 'warn' }]
      };
    }
    return {
      target: 'node:' + n.name, clock_warning: clockWarn || undefined,
      series: [mk('cpu', n.cpu_pct, n.cpu_pct > 70 ? 38 : 8, 3), mk('memory', n.mem_pct, 6, 1.2), mk('disk', n.disk_pct, 0.6, 0.15)]
    };
  }

  function serviceSeries(s, now, since) {
    var rand = rng('service:' + s.name);
    var down = s.response_ms == null;
    var base = Math.max(3, down ? 28 : (s.state === 'up' ? s.response_ms : s.response_ms * 0.12));
    var end = down ? Date.parse(s.since) - STEP : now;
    var ts = times(end);
    var ramp = s.state === 'warn' ? Math.max(0, Math.round((Date.parse(s.since) - ts[0]) / STEP)) : ts.length;
    var last = down ? base * 1.6 : s.response_ms;
    var vals = ts.map(function (t, i) {
      var noise = (rand() - 0.5) * base * 0.35 + Math.sin(i / 7) * base * 0.08;
      if (down) return Math.max(1, base + noise + (i > ts.length - 8 ? (i - ts.length + 8) * base * 0.12 : 0));
      if (i < ramp) return Math.max(1, base + noise);
      var k = Math.min(1, (i - ramp) / Math.max(1, ts.length - 1 - ramp));
      return Math.max(1, base + (last - base) * Math.pow(k, 1.2) + noise * 0.4);
    });
    return {
      target: 'service:' + s.name,
      series: [{
        name: 'response_ms', unit: 'ms',
        points: ts.map(function (t, i) { return [t, r1(vals[i])]; }),
        thresholds: [{ label: 'WARN 300 ms', value: 300, level: 'warn' }]
      }]
    };
  }

  function create(name) {
    var scen = (name === 'grace' || name === 'offline' || name === 'arrive') ? 'normal' : name;
    var src = D[scen] || D.incident;
    var startedAt = Date.now();
    var delta = startedAt - BASE;

    function snapshot() {
      var now = Date.now();
      var d = shift(src, delta);
      // A healthy node has just reported; only the unreachable one ages.
      d.nodes.forEach(function (n, i) {
        if (n.state === 'healthy') n.last_heartbeat_at = new Date(now - 1500 - ((i * 1300) % 3500)).toISOString();
      });
      if (name === 'grace') {
        var left = Math.max(5, 60 - Math.round((now - startedAt) / 1000));
        d.observer = {
          restart_grace: true, grace_remaining_s: left, store_lagging: true, k8s_lagging: false,
          clock_warnings: ['master-2'],
          notes: ['Hub 재시작 직후: 마지막으로 알려진 상태를 보여 주는 중', 'DB 저장이 밀려 있습니다(탐지와 화면은 영향 없음)']
        };
        d.nodes[1].clock_warning = true;
      }
      if (name === 'arrive' && now - startedAt > 10000) {
        d.services.forEach(function (v) {
          if (v.name !== 'productcatalogservice') return;
          v.state = 'warn'; v.cause = 'latency'; v.response_ms = 342; v.incident_ids = ['inc-000099'];
          v.since = new Date(startedAt + 10000).toISOString();
        });
        d.incidents.unshift({
          id: 'inc-000099', kind: 'latency', target: 'productcatalogservice', open: true,
          severity: 'warn', max_severity: 'warn', class: 'latency',
          opened_at: new Date(startedAt + 10000).toISOString(), first_signal_at: new Date(startedAt + 4000).toISOString(),
          evidence: {
            rule: 'ADR-006 D4 · 응답 지연', threshold: '기준선 대비 3배 또는 300 ms 이상, 6회 연속',
            actual: '응답 p95 342 ms (기준선 42 ms)',
            points: [{ agent: 'master-1', outcome: 'ok', streak: 6, value_ms: 351, at: new Date(now - 4000).toISOString() }],
            result_at: new Date(now - 4000).toISOString()
          }
        });
      }
      return { now: now, d: d };
    }

    function count(list, keys) {
      var c = { total: list.length };
      keys.forEach(function (k) { c[k] = 0; });
      c.unknown = 0;
      list.forEach(function (x) { if (c[x.state] != null && x.state !== 'total') c[x.state]++; else c.unknown++; });
      return c;
    }

    function respond(path) {
      var u = new URL(path, location.href);
      var s = snapshot(), d = s.d, gen = new Date(s.now).toISOString();
      switch (u.pathname) {
        case '/api/v1/summary':
          return {
            generated_at: gen, cluster: d.cluster,
            nodes: count(d.nodes, ['healthy', 'suspected', 'unreachable']),
            services: count(d.services, ['up', 'warn', 'suspected', 'down']),
            open_incidents: d.incidents.filter(function (i) { return i.open; }).length,
            observer: d.observer
          };
        case '/api/v1/nodes': return { generated_at: gen, nodes: d.nodes };
        case '/api/v1/services': return { generated_at: gen, services: d.services };
        case '/api/v1/incidents':
          return { generated_at: gen, since: new Date(s.now - 3600000).toISOString(), incidents: d.incidents };
        case '/api/v1/topology': {
          var tp = d.topology || {};
          return { generated_at: gen, nodes: tp.nodes || [], edges: tp.edges || [], collectors_stopped: tp.collectors_stopped };
        }
        case '/api/v1/metrics': {
          var target = u.searchParams.get('target') || '';
          var kind = target.slice(0, target.indexOf(':')), id = target.slice(target.indexOf(':') + 1);
          var body = null;
          if (kind === 'node') {
            d.nodes.forEach(function (n) { if (n.name === id) body = nodeSeries(n, s.now, n.clock_warning); });
          } else if (kind === 'service') {
            d.services.forEach(function (v) { if (v.name === id) body = serviceSeries(v, s.now); });
          }
          if (!body) throw new Error('unknown target');
          body.generated_at = gen;
          body.since = new Date(s.now - WINDOW_MS).toISOString();
          return body;
        }
      }
      throw new Error('mock: no such path ' + u.pathname);
    }

    return function api(path) {
      return new Promise(function (resolve, reject) {
        if (name === 'offline' && Date.now() - startedAt > 12000) {
          reject(new Error('mock offline'));
          return;
        }
        setTimeout(function () {
          try { resolve(respond(path)); } catch (e) { reject(e); }
        }, 25);
      });
    };
  }

  window.ObserverMock = { create: create };
})();
