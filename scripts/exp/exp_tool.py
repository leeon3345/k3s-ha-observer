#!/usr/bin/env python3
"""Helper of scripts/exp/lib.sh: Hub access, incident matching and the report.

Standard library only; run it as `python3 -I exp_tool.py <command> ...`.

The Hub token is read from the environment variable HUB_TOKEN and sent as
"Authorization: Bearer"; it is never put in an argument list, a file or a log.
HUB_URL (also from the environment) is the query port of the Hub. Every file
this tool writes goes through redact(), which replaces IPv4 addresses with
<ip>: the experiment results must not carry the lab's addresses.

Commands (see main() for the arguments)
  now                         print the UTC time in ms
  snapshot                    save /api/v1/{summary,services,nodes,incidents,topology}
  export                      save /api/v1/export for a time range
  hub-check                   preflight: services up, no open incident
  hub-clock                   Hub clock minus this machine's clock, in ms
  warn-line                   the engine's WARN line for a service's latency
  transitions                 keep the Hub's "incident transition" log lines of a window
  watch                       poll /incidents every second, trace every change
  find / closed               ask the trace: opened? closed?
  node-healthy                is a node healthy with a newer heartbeat?
  clockdiff                   compare node clocks from `name t0 t1 epoch` lines
  isoms                       RFC 3339 time (argument) to unix ms
  event                       append one line to events.jsonl
  report                      build summary.md and results.json from a run dir
"""
import argparse
import datetime as dt
import json
import os
import re
import signal
import sys
import time
import urllib.error
import urllib.request

IPV4 = re.compile(r"\b(?:\d{1,3}\.){3}\d{1,3}\b")
CONFIRMED = ("down", "warn", "unreachable")
ENDPOINTS = ("summary", "services", "nodes", "incidents", "topology")


def redact(text):
    return IPV4.sub("<ip>", text)


def now_ms():
    return int(time.time() * 1000)


_TS = re.compile(r"^(\d{4})-(\d\d)-(\d\d)T(\d\d):(\d\d):(\d\d)(?:\.(\d+))?(Z|[+-]\d\d:\d\d)$")


def parse_ts(s):
    """RFC 3339 (Go's RFC3339Nano included) to unix ms, or None."""
    if not s or not isinstance(s, str):
        return None
    m = _TS.match(s)
    if not m:
        return None
    y, mo, d, h, mi, se, frac, tz = m.groups()
    ms = int((frac or "0")[:3].ljust(3, "0"))
    base = dt.datetime(int(y), int(mo), int(d), int(h), int(mi), int(se),
                       tzinfo=dt.timezone.utc)
    off = 0
    if tz != "Z":
        sign = 1 if tz[0] == "+" else -1
        off = sign * (int(tz[1:3]) * 3600 + int(tz[4:6]) * 60)
    return int((base.timestamp() - off) * 1000) + ms


def fmt_ts(ms):
    if ms is None:
        return "-"
    t = dt.datetime.fromtimestamp(ms / 1000.0, tz=dt.timezone.utc)
    return t.strftime("%Y-%m-%dT%H:%M:%S.") + "%03dZ" % (ms % 1000)


def fmt_clock(ms):
    if ms is None:
        return "-"
    return fmt_ts(ms)[11:]


def fmt_dur(ms):
    if ms is None:
        return "-"
    return "%.1fs" % (ms / 1000.0)


# ---------------------------------------------------------------- Hub access


class HubError(Exception):
    pass


def hub_get(path, timeout=6):
    base = os.environ.get("HUB_URL", "").rstrip("/")
    token = os.environ.get("HUB_TOKEN", "")
    if not base:
        raise HubError("HUB_URL is not set")
    if not token:
        raise HubError("HUB_TOKEN is not set")
    req = urllib.request.Request(base + path, headers={
        "Authorization": "Bearer " + token, "Accept": "application/json"})
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return json.loads(resp.read().decode("utf-8"))
    except urllib.error.HTTPError as e:
        raise HubError("GET %s: HTTP %d" % (path.split("?")[0], e.code))
    except (urllib.error.URLError, OSError, ValueError) as e:
        raise HubError("GET %s: %s" % (path.split("?")[0], type(e).__name__))


def write_text(path, text):
    os.makedirs(os.path.dirname(path) or ".", exist_ok=True)
    with open(path, "w", encoding="utf-8") as f:
        f.write(redact(text))


def append_line(path, obj):
    os.makedirs(os.path.dirname(path) or ".", exist_ok=True)
    with open(path, "a", encoding="utf-8") as f:
        f.write(redact(json.dumps(obj, ensure_ascii=False, sort_keys=True)) + "\n")


def cmd_snapshot(a):
    bad = 0
    for name in ENDPOINTS:
        path = "/api/v1/" + name
        if name == "incidents":
            path += "?since=" + fmt_ts(now_ms() - 3600 * 1000)
        try:
            body = hub_get(path)
        except HubError as e:
            print("snapshot %s: %s" % (name, e), file=sys.stderr)
            bad += 1
            continue
        write_text(os.path.join(a.dir, "%s-%s.json" % (a.prefix, name)),
                   json.dumps(body, ensure_ascii=False, indent=2, sort_keys=True) + "\n")
    return 1 if bad else 0


def cmd_export(a):
    since = fmt_ts(int(a.since_ms))
    until = fmt_ts(int(a.until_ms))
    try:
        body = hub_get("/api/v1/export?since=%s&until=%s" % (since, until), timeout=30)
    except HubError as e:
        print("export: %s" % e, file=sys.stderr)
        return 1
    write_text(os.path.join(a.dir, "%s-export.json" % a.prefix),
               json.dumps(body, ensure_ascii=False, indent=2, sort_keys=True) + "\n")
    return 0


def cmd_hub_check(a):
    """Preflight of the Hub: every service UP, no open incident, no grace."""
    problems = []
    try:
        s = hub_get("/api/v1/summary")
        inc = hub_get("/api/v1/incidents?since=" + fmt_ts(now_ms() - 3600 * 1000))
    except HubError as e:
        print("FAIL hub unreachable: %s" % e)
        return 1
    sv = s.get("services", {})
    total = sv.get("total", 0)
    if total == 0:
        problems.append("the Hub knows no service yet")
    for k in ("warn", "suspected", "down", "unknown"):
        if sv.get(k, 0):
            problems.append("%d service(s) %s" % (sv[k], k))
    if sv.get("up", 0) != total:
        problems.append("services up %d of %d" % (sv.get("up", 0), total))
    nd = s.get("nodes", {})
    if nd.get("healthy", 0) != nd.get("total", 0) or nd.get("total", 0) == 0:
        problems.append("nodes healthy %d of %d" % (nd.get("healthy", 0), nd.get("total", 0)))
    if s.get("open_incidents", 0):
        problems.append("%d open incident(s) in summary" % s["open_incidents"])
    open_list = [i for i in inc.get("incidents", []) if i.get("open")]
    if open_list:
        problems.append("open incidents: " + ", ".join(
            "%s/%s" % (i.get("kind"), i.get("target")) for i in open_list[:6]))
    ob = s.get("observer", {})
    if ob.get("restart_grace"):
        problems.append("the Hub is in its restart grace period")
    if ob.get("clock_warnings"):
        problems.append("clock warnings: " + ", ".join(ob["clock_warnings"]))
    if problems:
        print("FAIL " + "; ".join(problems))
        return 1
    print("OK services %d/%d up, nodes %d/%d healthy, 0 open incidents" % (
        sv.get("up", 0), total, nd.get("healthy", 0), nd.get("total", 0)))
    return 0


def cmd_hub_clock(a):
    """Hub clock minus ours (ms). The round trip is split in half."""
    offs = []
    for _ in range(5):
        t0 = now_ms()
        try:
            s = hub_get("/api/v1/summary", timeout=4)
        except HubError as e:
            print("hub-clock: %s" % e, file=sys.stderr)
            return 1
        t1 = now_ms()
        g = parse_ts(s.get("generated_at"))
        if g is None:
            print("hub-clock: no generated_at", file=sys.stderr)
            return 1
        offs.append((t1 - t0, g - (t0 + t1) // 2))
    offs.sort()  # the shortest round trip is the best estimate
    print(offs[0][1])
    return 0


def cmd_warn_line(a):
    try:
        m = hub_get("/api/v1/metrics?target=service:%s&since=15m" % a.service)
    except HubError as e:
        print("warn-line: %s" % e, file=sys.stderr)
        return 1
    for s in m.get("series", []):
        if s.get("name") != "response_ms":
            continue
        vals = [t["value"] for t in s.get("thresholds", []) if t.get("level") == "warn"]
        if vals:
            print("%g" % min(vals))
            return 0
    return 1


def cmd_node_healthy(a):
    try:
        n = hub_get("/api/v1/nodes")
    except HubError:
        return 1
    for node in n.get("nodes", []):
        if node.get("name") == a.node:
            hb = parse_ts(node.get("last_heartbeat_at"))
            if node.get("state") == "healthy" and hb is not None and hb > int(a.after_ms):
                print("healthy heartbeat=%s" % fmt_ts(hb))
                return 0
            print("%s heartbeat=%s" % (node.get("state"), fmt_ts(hb)))
            return 1
    print("node not listed")
    return 1


def cmd_clockdiff(a):
    """stdin: `name t_before_ms t_after_ms remote_epoch_seconds` per line."""
    rows = []
    for line in sys.stdin:
        p = line.split()
        if len(p) != 4:
            continue
        try:
            t0, t1, ep = float(p[1]), float(p[2]), float(p[3])
        except ValueError:
            print("FAIL %s: unreadable time" % p[0])
            return 1
        rows.append((p[0], ep * 1000.0 - (t0 + t1) / 2.0))
    if len(rows) < 2:
        print("FAIL fewer than two clocks")
        return 1
    lo, hi = min(r[1] for r in rows), max(r[1] for r in rows)
    spread = (hi - lo) / 1000.0
    detail = ", ".join("%s %+.0fms" % (n, o) for n, o in rows)
    verdict = "OK" if spread <= float(a.max_s) else "FAIL"
    print("%s spread %.2fs (limit %ss; offsets from the Mac: %s)" % (verdict, spread, a.max_s, detail))
    return 0 if verdict == "OK" else 1


# ------------------------------------------------------- spec and the trace


def split_list(s):
    return [x for x in (s or "").split(",") if x]


def spec_match(kinds, targets, inc):
    kind_ok = (not kinds) or "*" in kinds or inc.get("kind") in kinds
    t = inc.get("target", "") or ""
    tgt_ok = (not targets) or "*" in targets or any(x in t for x in targets)
    return kind_ok and tgt_ok


def pair_match(pairs, inc):
    """pairs: ["kind@target", ...]; `*` is a wildcard on either side."""
    for p in pairs:
        k, _, t = p.partition("@")
        if spec_match([k] if k else [], [t] if t else [], inc):
            return True
    return False


def load_jsonl(path):
    out = []
    try:
        with open(path, encoding="utf-8") as f:
            for line in f:
                line = line.strip()
                if not line:
                    continue
                try:
                    out.append(json.loads(line))
                except ValueError:
                    continue  # a half-written last line
    except FileNotFoundError:
        pass
    return out


def trace_incidents(records):
    """id -> {id, first_seen, history[], latest}. Times are ms."""
    incs = {}
    for r in records:
        inc = r.get("inc")
        if not inc or not inc.get("id"):
            continue
        e = incs.setdefault(inc["id"], {"id": inc["id"], "first_seen": r["t"],
                                        "history": [], "latest": None})
        e["history"].append({
            "t": r["t"], "severity": inc.get("severity"), "open": inc.get("open"),
            "class": inc.get("class"), "recovered_at": inc.get("recovered_at"),
            "closed_at": inc.get("closed_at")})
        e["latest"] = inc
    return incs


def opened_ms(inc):
    return parse_ts(inc.get("opened_at"))


def primary_incidents(incs, kinds, targets, since_ms):
    out = []
    for e in incs.values():
        inc = e["latest"]
        o = opened_ms(inc)
        if o is None or o < since_ms - int(os.environ.get("DETECT_TOLERANCE_MS", "1500")):
            continue
        if spec_match(kinds, targets, inc):
            out.append(e)
    out.sort(key=lambda e: opened_ms(e["latest"]))
    return out


def cmd_find(a):
    incs = trace_incidents(load_jsonl(a.trace))
    found = primary_incidents(incs, split_list(a.kinds), split_list(a.targets), int(a.since_ms))
    if not found:
        return 1
    conf = [e for e in found if any(h["severity"] in CONFIRMED for h in e["history"])]
    if conf:
        e = conf[0]
        print("%s %s" % (e["id"], e["latest"].get("severity")))
        return 0
    print("%s %s" % (found[0]["id"], found[0]["latest"].get("severity")))
    return 3


def cmd_closed(a):
    incs = trace_incidents(load_jsonl(a.trace))
    found = primary_incidents(incs, split_list(a.kinds), split_list(a.targets), int(a.since_ms))
    if not found:
        return 1
    still = [e for e in found if e["latest"].get("open")]
    if still:
        return 1
    print(" ".join(e["id"] for e in found))
    return 0


def sig(inc):
    return (inc.get("open"), inc.get("severity"), inc.get("max_severity"), inc.get("class"),
            inc.get("recovered_at"), inc.get("closed_at"), inc.get("node_incident_id"),
            len(inc.get("affected_services") or []), "recovery_evidence" in inc,
            bool(inc.get("recurrence")))


def cmd_watch(a):
    """Poll /incidents; write a record for a new incident and for every change."""
    stop = []

    def _stop(*_):
        stop.append(1)

    signal.signal(signal.SIGTERM, _stop)
    signal.signal(signal.SIGINT, _stop)
    last = {}
    since = fmt_ts(now_ms() - 15 * 60 * 1000)
    hub_down = False
    while not stop:
        t0 = now_ms()
        try:
            body = hub_get("/api/v1/incidents?since=" + since, timeout=4)
            t1 = now_ms()
            if hub_down:
                append_line(a.trace, {"t": t1, "note": "hub reachable again"})
                hub_down = False
            for inc in body.get("incidents", []):
                s = sig(inc)
                if last.get(inc.get("id")) != s:
                    last[inc.get("id")] = s
                    append_line(a.trace, {"t": t1, "t_req": t0, "inc": inc})
        except HubError as e:
            if not hub_down:
                append_line(a.trace, {"t": now_ms(), "note": "hub unreachable: %s" % e})
                hub_down = True
        slept = 0.0
        while not stop and slept < float(a.interval):
            time.sleep(0.1)
            slept += 0.1
    return 0


def cmd_transitions(a):
    """stdin: the Hub's log. Keep the `incident transition` lines (TASK-017) whose
    `at` is inside the window, mask addresses, write them as JSON lines."""
    lo, hi = int(a.since_ms), int(a.until_ms)
    kept = []
    for line in sys.stdin:
        line = line.strip()
        if not line.startswith("{"):
            continue
        try:
            rec = json.loads(line)
        except ValueError:
            continue
        if rec.get("msg") != "incident transition":
            continue
        at = parse_ts(rec.get("at"))
        if at is None or at < lo or at > hi:
            continue
        kept.append(rec)
    kept.sort(key=lambda r: parse_ts(r.get("at")) or 0)
    if kept:
        write_text(a.out, "".join(json.dumps(r, ensure_ascii=False, sort_keys=True) + "\n" for r in kept))
    print(len(kept))
    return 0


def cmd_event(a):
    rec = {"t": int(a.t) if a.t else now_ms()}
    rec["at"] = fmt_ts(rec["t"])
    rnd = os.environ.get("EXP_ROUND")
    if rnd:
        rec["round"] = int(rnd)
        rec["variant"] = os.environ.get("EXP_VARIANT", "")
    rec["type"] = a.type
    if a.json:
        rec.update(json.loads(a.json))
    for kv in a.fields:
        k, _, v = kv.partition("=")
        rec[k] = int(v) if re.fullmatch(r"-?\d+", v) and not k.endswith("id") else v
    append_line(a.file, rec)
    return 0


# ---------------------------------------------------------------- the report


def esc(s):
    return str(s).replace("|", "\\|").replace("\n", " ")


def evidence_line(inc):
    ev = inc.get("evidence") or {}
    parts = []
    if ev.get("rule"):
        parts.append(ev["rule"])
    if ev.get("actual"):
        parts.append("실측 " + ev["actual"])
    if ev.get("threshold"):
        parts.append("기준 " + ev["threshold"])
    return "; ".join(parts) if parts else "-"


def evidence_block(title, ev):
    """The full evidence, both as readable lines and as raw JSON."""
    out = ["**%s**" % title, ""]
    if isinstance(ev, dict):
        for k in ("rule", "threshold", "actual", "note", "result_at"):
            if ev.get(k):
                out.append("- %s: %s" % (k, ev[k]))
        if ev.get("k8s"):
            out.append("- k8s: " + "; ".join(ev["k8s"]))
        for p in ev.get("points") or []:
            out.append("- point %s: %s streak=%s value_ms=%s at=%s" % (
                p.get("agent"), p.get("outcome"), p.get("streak"), p.get("value_ms"), p.get("at")))
        if ev.get("truncated"):
            out.append("- (the Hub cut the evidence: truncated)")
    out += ["", "```json", json.dumps(ev, ensure_ascii=False, indent=2, sort_keys=True), "```", ""]
    return out


def classify(inc, spec, primary_ids, auto_related):
    """primary | forbidden | related | fp (spec comes from round_start)."""
    if inc["id"] in primary_ids:
        return "primary"
    if pair_match(spec.get("forbid", []), inc):
        return "forbidden"
    if pair_match(spec.get("related", []), inc):
        return "related"
    t = inc.get("target", "") or ""
    for x in auto_related:
        if x and x in t:
            return "related"
        if x in (inc.get("affected_services") or []) or x in (inc.get("dependency_of") or []):
            return "related"
    if inc.get("node_incident_id") in primary_ids and inc.get("node_incident_id"):
        return "related"
    return "fp"


def analyze_round(rnd, evs, incs, hub_events, fp_before_s, fp_after_s, log_rows=None):
    log_rows = log_rows or []
    by = {}
    for e in evs:
        by.setdefault(e["type"], []).append(e)

    def first(t, key="t"):
        return by[t][0][key] if t in by else None

    start = by["round_start"][0]
    spec = {"kinds": split_list(start.get("primary_kinds")),
            "targets": split_list(start.get("primary_targets")),
            "related": split_list(start.get("related")),
            "forbid": split_list(start.get("forbid"))}
    expect = start.get("expect", "detect")
    r = {"round": rnd, "variant": start.get("variant", ""), "expect": expect,
         "note": start.get("note", ""), "spec": spec}
    t_inj0, t_inj1 = first("inject_before"), first("inject_after")
    t_rec0, t_rec1 = first("recover_before"), first("recover_after")
    t_end = first("round_end")
    r.update(inject_before=t_inj0, inject_after=t_inj1, recover_before=t_rec0,
             recover_after=t_rec1, restored=first("restored"),
             restored_what=(by["restored"][0].get("what") if "restored" in by else None),
             hub_offset_ms=start.get("hub_offset_ms"),
             detect_event=by.get("detect_found", [None])[0],
             detect_timeout="detect_timeout" in by,
             recover_event=by.get("recover_found", [None])[0],
             recover_timeout="recover_timeout" in by,
             round_start=start["t"], round_end=t_end)
    baseline = t_inj0 is None
    primary_ids = set()
    if not baseline:
        prim = primary_incidents(incs, spec["kinds"], spec["targets"], t_inj0)
        # An incident is the experiment's only if it opened before the round ended.
        if t_end:
            prim = [e for e in prim if opened_ms(e["latest"]) <= t_end]
        primary_ids = {e["id"] for e in prim}
    else:
        prim = []
    r["primary"] = prim
    r["log_rows"] = [h for h in log_rows if h.get("incident_id") in primary_ids]
    r["log_available"] = bool(log_rows)
    # Detection.
    r["detected"] = False
    r["suspected_only"] = False
    if prim:
        e0 = prim[0]
        inc = e0["latest"]
        o = opened_ms(inc)
        r["opened_at"] = o
        r["first_seen"] = e0["first_seen"]
        r["first_signal_at"] = parse_ts(inc.get("first_signal_at"))
        r["severity"] = inc.get("severity")
        r["max_severity"] = inc.get("max_severity") or inc.get("severity")
        r["class"] = inc.get("class")
        r["incident"] = inc
        r["detect_ms"] = o - t_inj0
        r["detect_ms_after"] = o - t_inj1 if t_inj1 else None
        # The time the severity first reached down/warn/unreachable.
        conf = None
        src = "Hub event"
        ev_times = [parse_ts(h.get("at")) for h in hub_events
                    if h.get("incident_id") == inc["id"] and h.get("to") in CONFIRMED]
        ev_times = [t for t in ev_times if t is not None]
        log_times = [parse_ts(h.get("at")) for h in log_rows
                     if h.get("incident_id") == inc["id"] and h.get("to_severity") in CONFIRMED]
        log_times = [t for t in log_times if t is not None]
        if ev_times:
            conf = min(ev_times)
        elif log_times:
            conf, src = min(log_times), "Hub log"
        else:
            seen = [h["t"] for h in e0["history"] if h["severity"] in CONFIRMED]
            if seen:
                conf, src = min(seen), "script first seen"
        r["confirmed_at"], r["confirmed_src"] = conf, src
        r["confirmed_ms"] = (conf - t_inj0) if conf is not None else None
        r["detected"] = conf is not None
        r["suspected_only"] = conf is None
        # Recovery: every primary incident must have closed.
        closed = [parse_ts(e["latest"].get("closed_at")) for e in prim]
        rec = parse_ts(inc.get("recovered_at"))
        r["recovered_at"] = rec
        if all(c is not None for c in closed) and not any(e["latest"].get("open") for e in prim):
            r["closed_at"] = max(closed)
            base = t_rec0 if t_rec0 is not None else t_inj0
            r["recover_ms"] = r["closed_at"] - base
            r["recover_ms_restored"] = (r["closed_at"] - r["restored"]) if r["restored"] else None
        else:
            r["closed_at"] = None
            r["recover_ms"] = None
            r["recover_ms_restored"] = None
    # The window of the false-positive judgement.
    if baseline:
        w0, w1 = r["round_start"], t_end or now_ms()
    else:
        w0 = t_inj0 - fp_before_s * 1000
        last = max(x for x in (t_rec0, t_rec1, r.get("closed_at"),
                               r["recover_event"]["t"] if r["recover_event"] else None) if x) if (
            t_rec0 or t_rec1 or r.get("closed_at") or r["recover_event"]) else (t_end or now_ms())
        w1 = last + fp_after_s * 1000
    r["window"] = (w0, w1)
    fps, related, forbidden = [], [], []
    auto_related = list(spec["targets"])
    for e in incs.values():
        inc = e["latest"]
        o = opened_ms(inc)
        if o is None or o < w0 or o > w1:
            continue
        if e["id"] in primary_ids:
            continue
        if baseline or expect == "none":
            cls = "fp" if baseline else classify(inc, spec, set(), [])
            if not baseline and spec_match(spec["kinds"], spec["targets"], inc):
                cls = "control_fp"
        else:
            cls = classify(inc, spec, primary_ids, auto_related)
        if cls == "related":
            related.append(e)
        elif cls == "forbidden":
            forbidden.append(e)
        else:
            e = dict(e)
            e["control"] = (cls == "control_fp")
            fps.append(e)
    r["fp"], r["related"], r["forbidden"] = fps, related, forbidden
    if expect == "none" and not baseline and prim:
        # A control run: whatever matched the target is a false positive.
        r["control_fp"] = prim
    else:
        r["control_fp"] = []
    # Miss.
    if baseline:
        r["miss"] = "해당 없음(기준선)"
    elif expect == "none":
        r["miss"] = "해당 없음(대조: 탐지되면 오탐)"
    elif r["detected"]:
        r["miss"] = "아니오"
    elif r["suspected_only"]:
        r["miss"] = "Suspected만(확정 없음)"
    else:
        r["miss"] = "예(미탐)"
    return r


def hub_events_for(dirp, rnd, variant):
    p = os.path.join(dirp, "snapshots", "r%s-%s-export.json" % (rnd, variant))
    try:
        with open(p, encoding="utf-8") as f:
            return json.load(f).get("events", []) or []
    except (OSError, ValueError):
        return []


def log_rows_for(dirp, rnd, variant):
    return load_jsonl(os.path.join(dirp, "snapshots", "r%s-%s-hub-transitions.jsonl" % (rnd, variant)))


def transitions(e, hub_events):
    """Every state step of an incident: Hub events (exact) and script sightings."""
    rows = []
    for h in hub_events:
        if h.get("incident_id") == e["id"]:
            text = "%s %s → %s %s" % (h.get("type", ""), h.get("from", ""), h.get("to", ""),
                                      (h.get("reason") or h.get("detail") or "")[:120])
            rows.append((parse_ts(h.get("at")) or 0, "Hub", text.strip()))
    prev = None
    for h in e["history"]:
        key = (h["severity"], h["open"], h["class"])
        if key != prev:
            state = "open" if h["open"] else "closed"
            rows.append((h["t"], "script", "seen severity=%s class=%s %s" % (h["severity"], h["class"], state)))
            prev = key
    rows.sort(key=lambda x: (x[0], x[1]))
    return rows


def inc_cell(inc):
    return "%s · %s · %s" % (inc.get("severity", "-"), inc.get("class", "-"), evidence_line(inc))


def render_round(r, hub_events, out):
    v = r["variant"]
    out.append("### 회차 %s — %s" % (r["round"], v))
    out.append("")
    if r["note"]:
        out.append("- 메모: %s" % r["note"])
    out.append("- 기대: %s; 대상 종류 `%s`, 대상 `%s`" % (
        "탐지됨" if r["expect"] == "detect" else "탐지되지 않음(대조·기준선)",
        ",".join(r["spec"]["kinds"]) or "*", ",".join(r["spec"]["targets"]) or "*"))
    if r.get("hub_offset_ms") is not None:
        out.append("- Hub 시계 − Mac 시계: %+d ms (회차 시작 시점 측정)" % r["hub_offset_ms"])
    if r["inject_before"] is not None:
        out.append("- 주입: 직전 %s / 직후 %s (UTC)" % (fmt_ts(r["inject_before"]), fmt_ts(r["inject_after"])))
        out.append("- 복구 조치: 직전 %s / 직후 %s (UTC)" % (fmt_ts(r["recover_before"]), fmt_ts(r["recover_after"])))
    if r.get("restored"):
        out.append("- 독립 복구 신호(%s): %s" % (r.get("restored_what") or "restored", fmt_ts(r["restored"])))
    out.append("- 오탐 판정 창: %s ~ %s" % (fmt_ts(r["window"][0]), fmt_ts(r["window"][1])))
    out.append("")
    if r["primary"]:
        for e in r["primary"]:
            inc = e["latest"]
            out.append("**대상 장애 %s** (kind=%s target=%s)" % (inc["id"], inc.get("kind"), inc.get("target")))
            out.append("")
            out.append("| 항목 | 시각(UTC) |")
            out.append("|---|---|")
            out.append("| 첫 이상 신호 first_signal_at | %s |" % fmt_ts(parse_ts(inc.get("first_signal_at"))))
            out.append("| 엔진 판정 opened_at | %s |" % fmt_ts(opened_ms(inc)))
            if e is r["primary"][0]:
                out.append("| 확정(down·warn·unreachable) | %s (%s) |" % (
                    fmt_ts(r.get("confirmed_at")), r.get("confirmed_src")))
            out.append("| 스크립트가 처음 본 시각 | %s |" % fmt_ts(e["first_seen"]))
            out.append("| 첫 정상 recovered_at | %s |" % fmt_ts(parse_ts(inc.get("recovered_at"))))
            out.append("| 닫힘 closed_at | %s |" % fmt_ts(parse_ts(inc.get("closed_at"))))
            out.append("")
            out.append("상태 전이:")
            out.append("")
            for t, who, text in transitions(e, hub_events):
                out.append("- %s `%s` %s" % (fmt_clock(t), who, text))
            out.append("")
            rows = [h for h in r["log_rows"] if h.get("incident_id") == inc["id"]]
            out.append("**Hub 로그의 전이 근거** (`incident transition`)")
            out.append("")
            if rows:
                out.append("| 시각(UTC) | from → to | 근거 |")
                out.append("|---|---|---|")
                for h in rows:
                    out.append("| %s | %s → %s | %s |" % (
                        fmt_clock(parse_ts(h.get("at"))), h.get("from_severity", "?"), h.get("to_severity", "?"),
                        esc(evidence_line({"evidence": h.get("evidence") or {}}))))
                out.append("")
                for h in rows:
                    out += evidence_block("전이 근거 전문 %s → %s (%s)" % (
                        h.get("from_severity", "?"), h.get("to_severity", "?"), fmt_clock(parse_ts(h.get("at")))),
                        h.get("evidence") or {})
            else:
                out.append("전이 근거 로그 없음" + ("" if r["log_available"] else " (이 회차의 Hub 로그를 저장하지 못했거나 이미지에 전이 로그가 없다)"))
                out.append("")
            out += evidence_block("개시 근거(evidence)", inc.get("evidence") or {})
            if "recovery_evidence" in inc:
                out += evidence_block("복구 근거(recovery_evidence)", inc["recovery_evidence"])
            else:
                out.append("_복구 근거(recovery_evidence) 필드 없음: 이전 형식(근거는 개시 시점 값 하나)._")
                out.append("")
    elif r["expect"] == "detect":
        out.append("**대상 장애가 열리지 않았다.** `%s`" % r["miss"])
        out.append("")
    for title, lst in (("오탐 후보", r["fp"]), ("연관 표시(오탐 아님)", r["related"]),
                       ("금지 항목 위반(오탐)", r["forbidden"])):
        out.append("**%s**: %s" % (title, "없음" if not lst else ""))
        for e in lst:
            inc = e["latest"]
            out.append("- %s `%s/%s` %s opened %s — %s" % (
                inc["id"], inc.get("kind"), inc.get("target"), inc.get("severity"),
                fmt_clock(opened_ms(inc)), evidence_line(inc)))
            if "recovery_evidence" in inc:
                out.append("  - 복구 근거: %s" % esc(json.dumps(inc["recovery_evidence"], ensure_ascii=False))[:300])
        out.append("")
    if r["control_fp"]:
        out.append("**대조 회차 오탐**: 기준보다 낮은 지연에서 장애가 열렸다.")
        for e in r["control_fp"]:
            out.append("- %s `%s/%s` %s" % (e["id"], e["latest"].get("kind"), e["latest"].get("target"), e["latest"].get("severity")))
        out.append("")


def stats(vals):
    vals = [x for x in vals if x is not None]
    if not vals:
        return "-", "-", "-", 0
    return fmt_dur(min(vals)), fmt_dur(sum(vals) / len(vals)), fmt_dur(max(vals)), len(vals)


def cmd_report(a):
    d = a.dir
    evs = load_jsonl(os.path.join(d, "events.jsonl"))
    trace = load_jsonl(os.path.join(d, "incident-trace.jsonl"))
    incs = trace_incidents(trace)
    rounds = sorted({e["round"] for e in evs if "round" in e})
    meta = {}
    try:
        with open(os.path.join(d, "meta.json"), encoding="utf-8") as f:
            meta = json.load(f)
    except (OSError, ValueError):
        pass
    results = []
    for rn in rounds:
        revs = [e for e in evs if e.get("round") == rn]
        if not any(e["type"] == "round_start" for e in revs):
            continue
        variant = [e for e in revs if e["type"] == "round_start"][0].get("variant", "")
        he = hub_events_for(d, rn, variant)
        results.append((analyze_round(rn, revs, incs, he, int(a.fp_before), int(a.fp_after),
                                      log_rows_for(d, rn, variant)), he))

    out = ["# 실험 결과 — %s" % meta.get("experiment", os.path.basename(os.path.abspath(d))), ""]
    out.append("- 시작: %s UTC" % meta.get("started", "-"))
    out.append("- 회차 수: %d (반복 %s)" % (len(results), meta.get("repeat", "-")))
    out.append("- 시각은 모두 UTC. 탐지 지연 = Hub `opened_at` − 주입 직전 시각(Mac 시계), 복구 지연 = `closed_at` − 복구 조치 직전 시각.")
    out.append("- 오탐 판정 창: 주입 − %ss ~ 복구 + %ss. 대상과 무관한 장애만 \"오탐 후보\", 대상 서비스·의존 구간 표시는 \"연관 표시\"." % (a.fp_before, a.fp_after))
    out.append("- 오탐 후보는 후보일 뿐이다. 판정은 사람이 한다.")
    out += ["", "## 결과 표", ""]
    out.append("| 회차 | 변형 | 주입 시각 | 탐지 시각(opened_at) | 탐지 지연 | 심각도·원인·근거 | 복구 조치 시각 | 복구 탐지 시각 | 복구 지연 | 오탐 후보 | 미탐 여부 |")
    out.append("|---|---|---|---|---|---|---|---|---|---|---|")
    agg = {}
    for r, _ in results:
        base = r["inject_before"] is None
        if base:
            cells = [str(r["round"]), r["variant"], "(주입 없음)", "-", "-", "-", "-", "-", "-"]
        else:
            if r["primary"]:
                inc = r["incident"]
                det = fmt_clock(r["opened_at"])
                lat = fmt_dur(r["detect_ms"])
                if r.get("confirmed_ms") is not None and r["confirmed_at"] != r["opened_at"]:
                    lat += " (확정 +%s)" % fmt_dur(r["confirmed_ms"])
                cause = inc_cell(inc)
            else:
                det, lat, cause = "-", "-", "-"
            rec_t = fmt_clock(r["recover_before"]) if r["recover_before"] else "(조치 없음: 자동 복구)"
            if r["primary"] and r.get("closed_at"):
                closed, rl = fmt_clock(r["closed_at"]), fmt_dur(r["recover_ms"])
                if r.get("recover_ms_restored") is not None:
                    rl += " (독립 복구 신호 대비 %s)" % fmt_dur(r["recover_ms_restored"])
            elif r["primary"]:
                closed, rl = "미복구(대기 시간 초과)", "-"
            else:
                closed, rl = "-", "-"
            cells = [str(r["round"]), r["variant"], fmt_clock(r["inject_before"]), det, lat, cause,
                     rec_t, closed, rl]
        n_fp = len(r["fp"]) + len(r["forbidden"]) + len(r["control_fp"])
        fp_cell = str(n_fp) if not n_fp else "%d (%s)" % (n_fp, ", ".join(
            "%s/%s" % (e["latest"].get("kind"), e["latest"].get("target")) for e in (r["fp"] + r["forbidden"] + r["control_fp"])[:4]))
        if r["related"]:
            fp_cell += " + 연관 %d" % len(r["related"])
        cells += [fp_cell, r["miss"]]
        out.append("| " + " | ".join(esc(c) for c in cells) + " |")
        g = agg.setdefault(r["variant"], {"detect": [], "confirmed": [], "recover": [], "n": 0,
                                         "miss": 0, "fp": 0, "expect": r["expect"]})
        g["n"] += 1
        g["fp"] += n_fp
        if r["expect"] == "detect" and not base:
            g["detect"].append(r.get("detect_ms") if r["primary"] else None)
            g["confirmed"].append(r.get("confirmed_ms") if r["primary"] else None)
            g["recover"].append(r.get("recover_ms") if r["primary"] else None)
            if r["miss"] != "아니오":
                g["miss"] += 1
    out += ["", "## 탐지 지연 집계 (회차 사이 최소·평균·최대)", ""]
    out.append("| 변형 | 회차 | 탐지 지연 최소 | 평균 | 최대 | 확정 지연 평균 | 복구 지연 평균 | 미탐·미확정 | 오탐 후보 합계 |")
    out.append("|---|---|---|---|---|---|---|---|---|")
    for v, g in agg.items():
        if g["expect"] != "detect":
            out.append("| %s | %d | - | - | - | - | - | (탐지되지 않아야 함) | %d |" % (v, g["n"], g["fp"]))
            continue
        mn, av, mx, n = stats(g["detect"])
        _, cav, _, _ = stats(g["confirmed"])
        _, rav, _, _ = stats(g["recover"])
        out.append("| %s | %d | %s | %s | %s | %s | %s | %d | %d |" % (v, g["n"], mn, av, mx, cav, rav, g["miss"], g["fp"]))
    if any(r["inject_before"] is None for r, _ in results):
        for r, _ in results:
            if r["inject_before"] is None:
                hours = max(((r["window"][1] - r["window"][0]) / 3600000.0), 1e-9)
                out += ["", "기준선(E0): 열린 장애 %d건 / %.2f시간 = 시간당 %.2f건. 모두 오탐으로 센다." % (
                    len(r["fp"]), hours, len(r["fp"]) / hours)]
    out += ["", "## 회차별 상세", ""]
    for r, he in results:
        render_round(r, he, out)
    cmds = ""
    try:
        with open(os.path.join(d, "commands.log"), encoding="utf-8") as f:
            cmds = f.read()
    except OSError:
        pass
    out += ["## 사용한 명령어 (실제 실행 전문, IP는 `<ip>`, 노드는 이름으로 표기)", "", "```text", cmds.rstrip("\n"), "```", ""]
    snaps = []
    try:
        snaps = sorted(os.listdir(os.path.join(d, "snapshots")))
    except OSError:
        pass
    out += ["## 파일", "", "- `events.jsonl`: 모든 이벤트(UTC ms)",
            "- `incident-trace.jsonl`: 1초 간격 /incidents 관찰에서 변화가 있던 기록",
            "- `snapshots/`: %d개 (%s)" % (len(snaps), ", ".join(snaps[:6]) + (" ..." if len(snaps) > 6 else "")), ""]
    write_text(os.path.join(d, "summary.md"), "\n".join(out) + "\n")

    res = []
    for r, _ in results:
        res.append({k: r.get(k) for k in (
            "round", "variant", "expect", "inject_before", "inject_after", "recover_before",
            "recover_after", "restored", "opened_at", "first_seen", "first_signal_at", "severity",
            "class", "detect_ms", "confirmed_ms", "recovered_at", "closed_at", "recover_ms", "miss")})
        res[-1]["fp_candidates"] = len(r["fp"]) + len(r["forbidden"]) + len(r["control_fp"])
        res[-1]["related"] = len(r["related"])
    write_text(os.path.join(d, "results.json"), json.dumps(res, indent=2, ensure_ascii=False) + "\n")
    print("wrote %s" % os.path.join(d, "summary.md"))
    return 0


def main(argv=None):
    p = argparse.ArgumentParser(prog="exp_tool.py")
    sub = p.add_subparsers(dest="cmd", required=True)
    sub.add_parser("now")
    s = sub.add_parser("isoms")
    s.add_argument("iso")
    s = sub.add_parser("snapshot")
    s.add_argument("--dir", required=True)
    s.add_argument("--prefix", required=True)
    s = sub.add_parser("export")
    s.add_argument("--dir", required=True)
    s.add_argument("--prefix", required=True)
    s.add_argument("--since-ms", required=True)
    s.add_argument("--until-ms", required=True)
    sub.add_parser("hub-check")
    sub.add_parser("hub-clock")
    s = sub.add_parser("warn-line")
    s.add_argument("--service", required=True)
    s = sub.add_parser("transitions")
    s.add_argument("--out", required=True)
    s.add_argument("--since-ms", required=True)
    s.add_argument("--until-ms", required=True)
    s = sub.add_parser("watch")
    s.add_argument("--trace", required=True)
    s.add_argument("--interval", default="1")
    for name in ("find", "closed"):
        s = sub.add_parser(name)
        s.add_argument("--trace", required=True)
        s.add_argument("--since-ms", required=True)
        s.add_argument("--kinds", default="")
        s.add_argument("--targets", default="")
    s = sub.add_parser("node-healthy")
    s.add_argument("--node", required=True)
    s.add_argument("--after-ms", required=True)
    s = sub.add_parser("clockdiff")
    s.add_argument("--max-s", default="1")
    s = sub.add_parser("event")
    s.add_argument("--file", required=True)
    s.add_argument("--type", required=True)
    s.add_argument("--t")
    s.add_argument("--json")
    s.add_argument("fields", nargs="*")
    s = sub.add_parser("report")
    s.add_argument("dir")
    s.add_argument("--fp-before", default="60")
    s.add_argument("--fp-after", default="120")
    a = p.parse_args(argv)
    def isoms(a):
        v = parse_ts(a.iso)
        if v is None:
            return 1
        print(v)
        return 0

    fn = {"now": lambda _: print(now_ms()) or 0, "isoms": isoms, "snapshot": cmd_snapshot, "export": cmd_export,
          "hub-check": cmd_hub_check, "hub-clock": cmd_hub_clock, "warn-line": cmd_warn_line, "transitions": cmd_transitions,
          "watch": cmd_watch, "find": cmd_find, "closed": cmd_closed,
          "node-healthy": cmd_node_healthy, "clockdiff": cmd_clockdiff, "event": cmd_event,
          "report": cmd_report}[a.cmd]
    return fn(a)


if __name__ == "__main__":
    sys.exit(main())
