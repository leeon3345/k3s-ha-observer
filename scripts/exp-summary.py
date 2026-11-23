#!/usr/bin/env python3
"""Summarise experiment record folders into the tables of the report's result
section (TASK-013 Scope 4). Run it on the Mac, standard library only:

    python3 -I scripts/exp-summary.py docs/experiments/E2-a/2026-11-24-r1
    python3 -I scripts/exp-summary.py docs/experiments            # every run
    python3 -I scripts/exp-summary.py --self-test

A record folder is made by scripts/exp.sh (see its header): `timeline`,
`meta.txt`, `bundle-run.json`, and for E5-H more bundles. The summary reads
them and changes nothing.

How the numbers are taken (Playbook §9, ADR-006 Context, ADR-005 D4):

  first signal delay  first_signal_at of the incident - injection
  detection delay     the CONFIRMED time - injection. Confirmed is the time the
                      incident reached DOWN / UNREACHABLE / WARN (the incident
                      event whose `to` equals the incident's worst severity),
                      not the time it opened as Suspected. If the bundle has no
                      such event, opened_at is used and the row says so (*).
  recovery time       `restored` mark - recovery start. Recovery start is the
                      `recover` mark, or the injection time when nobody acted.
  first normal delay  the engine's first normal result - the real recovery time
                      (`restored`, else `recover`, else injection). The time
                      comes from the "recovered at ..." text of the
                      incident_closed event, because the bundle's recovered_at
                      can be the close time (see recovered_time()).
  recovery confirmed  closed_at of the incident - the real recovery time. The
                      close waits for the one-minute error rate to drain
                      (ADR-006 D4-1, D6), so it can be up to about a minute
                      after the first normal result.
  false positive      an incident opened between the start and the injection
                      (or, for NORMAL, between start and end), and incidents
                      during the run whose target is not the experiment's
                      target. These are CANDIDATES; a human decides.
  false negative      no incident for the target was confirmed between the
                      injection and the end of the run. Confirmed later than the
                      expected upper bound is "exceeded", not a miss.

Hub times are shifted by the clock offset exp.sh measured at the start
(meta.txt hub_clock_offset_ms) so that they compare with the host clock the
marks were written with. --no-clock-correction turns that off.
"""

import argparse
import datetime
import json
import os
import re
import sys
import tempfile
import unittest

# Expected upper bounds in seconds (TASK-013 Scope 2 table). None = measure only.
LIMITS_S = {"E1": 30, "E2-a": 11, "E2-b": 11, "E2-c": 13, "E5": 16}
ORDER = ["NORMAL", "E1", "E1-b", "E2-a", "E2-b", "E2-c", "E3", "E4", "E5", "E5-H"]
# Services that count as "the target" besides the one named on `begin`.
EXTRA_TARGETS = {"E4": ["frontend"]}
SLACK_S = 5.0

TS_RE = re.compile(r"^(\d{4})-(\d{2})-(\d{2})T(\d{2}):(\d{2}):(\d{2})(?:\.(\d+))?(Z|[+-]\d{2}:\d{2})$")


def parse_ts(s):
    """RFC 3339 -> aware UTC datetime, or None. Not fromisoformat: older Pythons
    on a Mac do not read the Z suffix or nine fractional digits."""
    if not s:
        return None
    m = TS_RE.match(s.strip())
    if not m:
        return None
    y, mo, d, h, mi, se = (int(x) for x in m.groups()[:6])
    frac = int((m.group(7) or "0").ljust(6, "0")[:6])
    dt = datetime.datetime(y, mo, d, h, mi, se, frac, tzinfo=datetime.timezone.utc)
    z = m.group(8)
    if z != "Z":
        sign = 1 if z[0] == "+" else -1
        off = datetime.timedelta(hours=int(z[1:3]), minutes=int(z[4:6]))
        dt = dt - sign * off
    return dt


def secs(a, b):
    """b - a in seconds, None if either is missing."""
    if a is None or b is None:
        return None
    return (b - a).total_seconds()


def fmt(x, nd=1):
    return "-" if x is None else ("%.*f" % (nd, x))


# --- loading ----------------------------------------------------------------


def read_kv(path):
    out = {}
    if not os.path.exists(path):
        return out
    with open(path, encoding="utf-8") as f:
        for line in f:
            line = line.rstrip("\n")
            if "=" in line and not line.startswith("#"):
                k, v = line.split("=", 1)
                out[k.strip()] = v.strip()
    return out


def read_timeline(path):
    rows = []
    if not os.path.exists(path):
        return rows
    with open(path, encoding="utf-8") as f:
        for line in f:
            line = line.rstrip("\n")
            if not line or line.startswith("#"):
                continue
            p = line.split("\t")
            if len(p) < 3:
                continue
            rows.append(
                {
                    "at": parse_ts(p[0]),
                    "logged": parse_ts(p[1]),
                    "kind": p[2],
                    "memo": p[3] if len(p) > 3 else "",
                }
            )
    return rows


def load_run(path):
    meta = read_kv(os.path.join(path, "meta.txt"))
    exp = meta.get("exp") or os.path.basename(os.path.dirname(path.rstrip("/")))
    run = {
        "dir": path,
        "exp": exp,
        "name": meta.get("run") or os.path.basename(path.rstrip("/")),
        "meta": meta,
        "timeline": read_timeline(os.path.join(path, "timeline")),
        "bundles": {},
        "warnings": [],
    }
    for fn in sorted(os.listdir(path)):
        m = re.match(r"^bundle-(.+)\.json$", fn)
        if not m:
            continue
        try:
            with open(os.path.join(path, fn), encoding="utf-8") as f:
                run["bundles"][m.group(1)] = json.load(f)
        except (OSError, ValueError) as e:
            run["warnings"].append("%s unreadable: %s" % (fn, e))
    return run


def find_runs(paths):
    found = []
    for p in paths:
        if os.path.exists(os.path.join(p, "timeline")):
            found.append(p)
            continue
        for root, dirs, files in os.walk(p):
            depth = root[len(p):].count(os.sep)
            if "timeline" in files:
                found.append(root)
                dirs[:] = []
            elif depth >= 3:
                dirs[:] = []
    return found


# --- analysis ---------------------------------------------------------------


def first_row(rows, kind):
    for r in rows:
        if r["kind"] == kind:
            return r
    return None


def match_incident(inc, targets):
    """Does the incident belong to the experiment's target?"""
    if not targets:
        return None  # unknown
    hay = [str(inc.get("target", ""))] + [str(x) for x in (inc.get("affected_services") or [])]
    hay += [str(x) for x in (inc.get("dependency_of") or [])]
    return any(t and t in h for t in targets for h in hay)


def confirm_time(inc, events):
    """(time, source): the moment the incident reached its worst severity.
    Suspected alone is not a confirmation."""
    sev = inc.get("max_severity") or inc.get("severity")
    if sev == "suspected":
        return None, "suspected_only"
    cands = []
    for e in events:
        if e.get("incident_id") == inc.get("id") and e.get("type") in ("incident_opened", "incident_updated") and e.get("to") == sev:
            t = parse_ts(e.get("at"))
            if t is not None:
                cands.append(t)
    if cands:
        return min(cands), "event"
    return parse_ts(inc.get("opened_at")), "opened_at"


RECOVERED_RE = re.compile(r"recovered at (\S+?),")


def recovered_time(raw, events):
    """(time, source). The Hub fills an incident's recovered_at from the state
    just before the closing evaluation, and falls back to the close time when
    that state has no recovery time yet (internal/hub/incidents.go
    closedFromState). A real run (2026-11-23, E2-a) then showed recovered_at ==
    closed_at while the engine's own incident_closed event said "recovered at
    <first normal result>". The event is the engine's value, so it wins. Its
    resolution is one second."""
    for e in events:
        if e.get("incident_id") == raw.get("id") and e.get("type") == "incident_closed":
            m = RECOVERED_RE.search(str(e.get("detail", "")))
            if m:
                t = parse_ts(m.group(1))
                if t is not None:
                    return t, "event"
    return parse_ts(raw.get("recovered_at")), "bundle"


def analyze(run, clock_correction=True, slack=SLACK_S):
    exp = run["exp"]
    tl = run["timeline"]
    meta = run["meta"]
    res = {
        "exp": exp,
        "name": run["name"],
        "target": meta.get("target", ""),
        "notes": [],
        "warnings": list(run["warnings"]),
        "incidents": [],
        "limit": LIMITS_S.get(exp),
    }
    try:
        offset_ms = int(meta.get("hub_clock_offset_ms", "0"))
    except ValueError:
        offset_ms = 0
    offset = datetime.timedelta(milliseconds=offset_ms) if clock_correction else datetime.timedelta(0)
    res["offset_ms"] = offset_ms
    if abs(offset_ms) > 2000:
        res["warnings"].append("Hub clock differs from the host by %d ms" % offset_ms)

    def hub(t):  # Hub time -> host time
        return None if t is None else t - offset

    begin = first_row(tl, "begin")
    end = first_row(tl, "end")
    inject = first_row(tl, "inject")
    recover = first_row(tl, "recover")
    restored = first_row(tl, "restored")
    res["begin"] = begin["at"] if begin else parse_ts(meta.get("begin_at"))
    res["end"] = end["at"] if end else None
    res["inject"] = inject["at"] if inject else None
    for kind in ("inject", "recover", "restored"):
        n = sum(1 for r in tl if r["kind"] == kind)
        if n > 1:
            res["warnings"].append("%d '%s' marks, the first is used" % (n, kind))
    if end is None:
        res["warnings"].append("the run has no end row")

    bundle = run["bundles"].get("run")
    if bundle is None:
        res["warnings"].append("no bundle-run.json")
        bundle = {}
    events = bundle.get("events") or []
    for g in bundle.get("gaps") or []:
        res["warnings"].append("bundle gap: %s %s..%s %s" % (g.get("section"), g.get("from"), g.get("to"), g.get("reason", "")))

    targets = [t for t in re.split(r"[,\s]+", res["target"]) if t] + EXTRA_TARGETS.get(exp, [])
    if res["target"] == "":
        targets = []

    incs = []
    for raw in bundle.get("incidents") or []:
        ct, src = confirm_time(raw, events)
        rt, rsrc = recovered_time(raw, events)
        incs.append(
            {
                "id": raw.get("id"),
                "kind": raw.get("kind"),
                "target": raw.get("target"),
                "class": raw.get("class", ""),
                "max": raw.get("max_severity") or raw.get("severity"),
                "open": bool(raw.get("open")),
                "opened": hub(parse_ts(raw.get("opened_at"))),
                "first_signal": hub(parse_ts(raw.get("first_signal_at"))),
                "recovered": hub(rt),
                "recovered_src": rsrc,
                "closed": hub(parse_ts(raw.get("closed_at"))),
                "confirm": hub(ct),
                "confirm_src": src,
                "node_incident_id": raw.get("node_incident_id", ""),
                "match": match_incident(raw, targets),
                "recurrence": bool(raw.get("recurrence")),
            }
        )
    incs.sort(key=lambda i: (i["opened"] is None, i["opened"]))

    b0 = res["begin"]
    if exp == "NORMAL":
        e1 = res["end"]
        fp = [i for i in incs if i["opened"] and b0 and secs(b0, i["opened"]) >= -slack and (e1 is None or secs(i["opened"], e1) >= -slack)]
        res["fp_incidents"] = fp
        res["hours"] = secs(b0, e1) / 3600 if b0 and e1 else None
        res["incidents"] = fp
        res["verdict"] = "FP %d" % len(fp)
        return res

    inj = res["inject"]
    if inj is None:
        res["warnings"].append("no inject mark: no delays")
        res["verdict"] = "주입 시각 없음"
        res["incidents"] = incs
        return res

    pre = [i for i in incs if i["opened"] and b0 and secs(b0, i["opened"]) >= -slack and secs(i["opened"], inj) > slack]
    during = [i for i in incs if i["opened"] and secs(inj, i["opened"]) >= -slack]
    res["pre"] = pre
    res["incidents"] = pre + during

    matched = [i for i in during if i["match"] is not False]
    res["n_during"] = len(during)
    res["n_mismatch"] = sum(1 for i in during if i["match"] is False)
    res["n_pre"] = len(pre)

    confirmed = sorted((i for i in matched if i["confirm"]), key=lambda i: i["confirm"])
    primary = confirmed[0] if confirmed else None
    suspected_only = [i for i in matched if i["confirm_src"] == "suspected_only"]
    res["primary"] = primary

    if primary is None:
        res["verdict"] = "Suspected만" if suspected_only else "미탐"
        res["detect_s"] = None
        res["first_signal_s"] = secs(inj, suspected_only[0]["first_signal"]) if suspected_only else None
        res["opened_s"] = secs(inj, suspected_only[0]["opened"]) if suspected_only else None
    else:
        res["detect_s"] = secs(inj, primary["confirm"])
        res["first_signal_s"] = secs(inj, primary["first_signal"])
        res["opened_s"] = secs(inj, primary["opened"])
        if res["limit"] is None:
            res["verdict"] = "측정"
        elif res["detect_s"] <= res["limit"]:
            res["verdict"] = "상한 내"
        else:
            res["verdict"] = "초과"

    rec_start = (recover or inject)["at"]
    real = restored["at"] if restored else (recover["at"] if recover else inj)
    res["recover_ref"] = "restored" if restored else ("recover" if recover else "inject")
    res["recovery_time_s"] = secs(rec_start, restored["at"]) if restored else None
    res["first_normal_s"] = secs(real, primary["recovered"]) if primary is not None else None
    if primary is None:
        res["recovery_detect_s"] = None
        res["closed_state"] = "-"
    elif primary["open"] or primary["closed"] is None:
        res["recovery_detect_s"] = None
        res["closed_state"] = "열림"
    else:
        res["recovery_detect_s"] = secs(real, primary["closed"])
        res["closed_state"] = "닫힘"

    if primary is not None and primary["kind"] == "node":
        linked = [i for i in during if i["node_incident_id"] == primary["id"]]
        res["linked"] = linked
        res["unlinked_availability"] = [
            i for i in during if i["kind"] == "availability" and i["node_incident_id"] != primary["id"] and i is not primary
        ]

    for r in tl:
        if r["kind"] == "note" and r["at"] is not None:
            res["notes"].append((secs(inj, r["at"]), r["memo"]))

    # E5-H: does an incident open before the stop carry over under the same ID?
    # The baseline is the bundles saved before the stop: `before` (exp.sh begin)
    # and `pre-stop` (exp.sh bundle E5-H pre-stop, after an incident was opened).
    pre_labels = ("before", "pre-stop")
    ids = []
    for label in pre_labels:
        for i in (run["bundles"].get(label) or {}).get("incidents") or []:
            if i.get("open") and i.get("id") not in ids:
                ids.append(i.get("id"))
    if exp == "E5-H":
        carry = []
        for label, b in sorted(run["bundles"].items()):
            if label in pre_labels:
                continue
            by_id = {i.get("id"): i for i in (b.get("incidents") or [])}
            for i in ids:
                carry.append((label, i, by_id.get(i)))
        res["carry"] = carry
        res["hub_ids"] = [(label, b.get("hub_instance_id", "-")) for label, b in sorted(run["bundles"].items())]
        res["observer_events"] = [
            e for e in events if e.get("type") == "observer" and (e.get("reason") in ("observer_restart", "PERSIST_GAP") or "PERSIST_GAP" in str(e.get("detail", "")))
        ]
    return res


# --- rendering ----------------------------------------------------------------


def render(results):
    out = []
    ordered = sorted(results, key=lambda r: (ORDER.index(r["exp"]) if r["exp"] in ORDER else 99, r["name"]))

    normal = [r for r in ordered if r["exp"] == "NORMAL"]
    other = [r for r in ordered if r["exp"] != "NORMAL"]

    if normal:
        out.append("### 오탐 측정 (정상 구간)\n")
        out.append("| 런 | 구간(시간) | 열린 Incident(오탐 후보) | 목록 |")
        out.append("|---|---|---|---|")
        for r in normal:
            lst = ", ".join("%s %s/%s" % (i["id"], i["kind"], i["target"]) for i in r["fp_incidents"]) or "-"
            out.append("| %s | %s | %d | %s |" % (r["name"], fmt(r.get("hours"), 2), len(r["fp_incidents"]), lst))
        out.append("")

    if other:
        out.append("### 실험별 결과\n")
        out.append("| 실험 | 런 | 대상 | 첫 신호 지연(s) | 탐지 지연(s) | 상한(s) | 판정 | 복구 시간(s) | 첫 정상 지연(s) | 복구 확정 지연(s) | Incident | 주입 전 열림 | 대상 불일치 | 분류 |")
        out.append("|---|---|---|---|---|---|---|---|---|---|---|---|---|---|")
        for r in other:
            p = r.get("primary")
            star = "*" if p and p["confirm_src"] == "opened_at" else ""
            cls = (p["class"] or "-") if p else "-"
            rd = fmt(r.get("recovery_detect_s"))
            if r.get("closed_state") == "열림":
                rd = "열림"
            out.append(
                "| %s | %s | %s | %s | %s%s | %s | %s | %s | %s | %s | %d | %d | %d | %s |"
                % (
                    r["exp"],
                    r["name"],
                    r["target"] or "-",
                    fmt(r.get("first_signal_s")),
                    fmt(r.get("detect_s")),
                    star,
                    r["limit"] if r["limit"] is not None else "측정",
                    r["verdict"],
                    fmt(r.get("recovery_time_s")),
                    fmt(r.get("first_normal_s")),
                    rd,
                    r.get("n_during", 0),
                    r.get("n_pre", 0),
                    r.get("n_mismatch", 0),
                    cls,
                )
            )
        out.append("")
        out.append("`*` = 확정 시각을 이벤트에서 찾지 못해 opened_at을 썼다. 복구 지연의 기준: 실제 복구 시각 = restored 표시, 없으면 recover, 그것도 없으면 주입 시각. 첫 정상 = 엔진이 처음 정상 결과를 본 시각, 확정 = Incident가 닫힌 시각(오류율 창이 비는 시간 때문에 첫 정상보다 최대 약 1분 늦다, ADR-006 D4-1).")
        out.append("")

        groups = {}
        for r in other:
            groups.setdefault(r["exp"], []).append(r)
        out.append("### 실험별 집계\n")
        out.append("| 실험 | 런 수 | 탐지 지연 평균(s) | 최대(s) | 상한 내 | 초과 | 미탐 | 오탐 후보(주입 전+불일치) |")
        out.append("|---|---|---|---|---|---|---|---|")
        for exp, rs in groups.items():
            ds = [r["detect_s"] for r in rs if r.get("detect_s") is not None]
            avg = sum(ds) / len(ds) if ds else None
            out.append(
                "| %s | %d | %s | %s | %d | %d | %d | %d |"
                % (
                    exp,
                    len(rs),
                    fmt(avg),
                    fmt(max(ds) if ds else None),
                    sum(1 for r in rs if r["verdict"] == "상한 내"),
                    sum(1 for r in rs if r["verdict"] == "초과"),
                    sum(1 for r in rs if r["verdict"] in ("미탐", "Suspected만")),
                    sum(r.get("n_pre", 0) + r.get("n_mismatch", 0) for r in rs),
                )
            )
        out.append("")

        out.append("### Incident 상세\n")
        out.append("| 실험·런 | ID | 종류 | 대상 | 최고 단계 | 분류 | 첫 신호(s) | 열림(s) | 확정(s) | 첫 정상(s) | 닫힘(s) | 대상 | 비고 |")
        out.append("|---|---|---|---|---|---|---|---|---|---|---|---|---|")
        for r in other:
            inj = r.get("inject")
            for i in r["incidents"]:
                where = "주입 전" if i in r.get("pre", []) else "주입 후"
                tag = {True: "일치", False: "불일치", None: "-"}[i["match"]]
                notes = [where]
                if i["recurrence"]:
                    notes.append("재발")
                if i["node_incident_id"]:
                    notes.append("노드 %s 아래" % i["node_incident_id"])
                if i["open"]:
                    notes.append("열림")
                out.append(
                    "| %s %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s | %s |"
                    % (
                        r["exp"],
                        r["name"],
                        i["id"],
                        i["kind"],
                        i["target"],
                        i["max"],
                        i["class"] or "-",
                        fmt(secs(inj, i["first_signal"])),
                        fmt(secs(inj, i["opened"])),
                        fmt(secs(inj, i["confirm"])),
                        fmt(secs(inj, i["recovered"])),
                        fmt(secs(inj, i["closed"])),
                        tag,
                        ", ".join(notes),
                    )
                )
        out.append("")

        for r in other:
            if r.get("linked") is not None:
                out.append("**%s %s** 노드 Incident 아래에 묶인 서비스 Incident: %d개 (%s)." % (r["exp"], r["name"], len(r["linked"]), ", ".join(i["target"] for i in r["linked"]) or "-"))
                if r.get("unlinked_availability"):
                    out.append("묶이지 않은 가용성 Incident: %s" % ", ".join("%s(%s)" % (i["id"], i["target"]) for i in r["unlinked_availability"]))
                out.append("")
            if r.get("hub_ids") is not None:
                out.append("**%s %s** Hub 인스턴스: %s" % (r["exp"], r["name"], ", ".join("%s=%s" % x for x in r["hub_ids"])))
                for label, iid, now in r.get("carry", []):
                    state = "없음" if now is None else ("열림" if now.get("open") else "닫힘")
                    out.append("- 주입 전 열린 %s -> bundle-%s: %s" % (iid, label, state))
                for e in r.get("observer_events", []):
                    out.append("- 관측자 이벤트 %s %s %s" % (e.get("at"), e.get("reason"), e.get("detail", "")))
                out.append("")
            if r["notes"]:
                out.append("**%s %s** 메모 (주입 기준 초):" % (r["exp"], r["name"]))
                for d, memo in r["notes"]:
                    out.append("- %s s: %s" % (fmt(d), memo))
                out.append("")

    warn = [(r["exp"], r["name"], w) for r in ordered for w in r["warnings"]]
    if warn:
        out.append("### 확인할 것\n")
        for e, n, w in warn:
            out.append("- %s %s: %s" % (e, n, w))
        out.append("")
    return "\n".join(out)


# --- self test ----------------------------------------------------------------


def _write(path, text):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w", encoding="utf-8") as f:
        f.write(text)


def make_run(root, exp, name, meta, rows, run_bundle, extra_bundles=None):
    d = os.path.join(root, exp, name)
    m = {"exp": exp, "run": name}
    m.update(meta)
    _write(os.path.join(d, "meta.txt"), "".join("%s=%s\n" % kv for kv in m.items()))
    _write(os.path.join(d, "timeline"), "".join("%s\t%s\t%s\t%s\n" % (at, at, kind, memo) for at, kind, memo in rows))
    if run_bundle is not None:
        _write(os.path.join(d, "bundle-run.json"), json.dumps(run_bundle))
    for label, b in (extra_bundles or {}).items():
        _write(os.path.join(d, "bundle-%s.json" % label), json.dumps(b))
    return d


def inc(i, kind, target, sev, opened, first, closed=None, recovered=None, **kw):
    d = {"id": i, "kind": kind, "target": target, "open": closed is None, "severity": sev, "max_severity": sev, "opened_at": opened, "first_signal_at": first}
    if closed:
        d["closed_at"] = closed
    if recovered:
        d["recovered_at"] = recovered
    d.update(kw)
    return d


def ev(at, typ, iid, to):
    return {"at": at, "type": typ, "incident_id": iid, "to": to}


class SummaryTest(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.tmp = tempfile.TemporaryDirectory()
        r = cls.tmp.name
        # E2-a: Suspected at +7, DOWN at +10, restored by Pod Ready at +30, closed at +45.
        # A pre-injection incident and an unrelated one are the FP candidates.
        make_run(
            r, "E2-a", "2026-11-24-r1",
            {"target": "emailservice", "begin_at": "2026-11-24T09:58:00Z", "hub_clock_offset_ms": "0"},
            [
                ("2026-11-24T09:58:00Z", "begin", "target=emailservice"),
                ("2026-11-24T10:00:00Z", "inject", "delete pod"),
                ("2026-11-24T10:00:30Z", "restored", "pod Ready"),
                ("2026-11-24T10:01:30Z", "end", ""),
            ],
            {
                "hub_instance_id": "hub-A",
                "incidents": [
                    inc("inc-000001", "availability", "emailservice", "down", "2026-11-24T10:00:07Z", "2026-11-24T10:00:05Z",
                        closed="2026-11-24T10:00:45Z", recovered="2026-11-24T10:00:45Z", **{"class": "process_stopped_or_no_backend"}),
                    inc("inc-000000", "latency", "redis-cart", "warn", "2026-11-24T09:59:00Z", "2026-11-24T09:58:50Z",
                        closed="2026-11-24T09:59:40Z"),
                    inc("inc-000002", "latency", "cartservice", "warn", "2026-11-24T10:00:20Z", "2026-11-24T10:00:15Z",
                        closed="2026-11-24T10:00:50Z"),
                ],
                "events": [
                    ev("2026-11-24T10:00:07Z", "incident_opened", "inc-000001", "suspected"),
                    ev("2026-11-24T10:00:10Z", "incident_updated", "inc-000001", "down"),
                    {"at": "2026-11-24T10:00:45Z", "type": "incident_closed", "incident_id": "inc-000001", "to": "closed",
                     "detail": "recovered at 2026-11-24T10:00:31Z, confirmed at 2026-11-24T10:00:45Z"},
                ],
            },
        )
        # E5: the Hub clock is 2 s ahead; a node incident and a linked service incident.
        make_run(
            r, "E5", "2026-11-24-r1",
            {"target": "master-1", "begin_at": "2026-11-24T11:00:00Z", "hub_clock_offset_ms": "2000"},
            [
                ("2026-11-24T11:00:00Z", "begin", ""),
                ("2026-11-24T11:02:00Z", "inject", "force stop"),
                ("2026-11-24T11:04:00Z", "recover", "start vm"),
                ("2026-11-24T11:04:40Z", "restored", "node Ready"),
                ("2026-11-24T11:06:00Z", "end", ""),
            ],
            {
                "incidents": [
                    inc("inc-000010", "node", "master-1", "unreachable", "2026-11-24T11:02:12Z", "2026-11-24T11:02:08Z",
                        closed="2026-11-24T11:05:00Z", recovered="2026-11-24T11:04:44Z", **{"class": "node_failure_suspected"}),
                    inc("inc-000011", "availability", "cartservice", "down", "2026-11-24T11:02:14Z", "2026-11-24T11:02:09Z",
                        closed="2026-11-24T11:05:10Z", node_incident_id="inc-000010"),
                ],
                "events": [
                    ev("2026-11-24T11:02:12Z", "incident_opened", "inc-000010", "suspected"),
                    ev("2026-11-24T11:02:17Z", "incident_updated", "inc-000010", "unreachable"),
                    ev("2026-11-24T11:02:14Z", "incident_opened", "inc-000011", "down"),
                ],
            },
        )
        # E1: nothing was detected.
        make_run(
            r, "E1", "2026-11-24-r1",
            {"target": "emailservice", "begin_at": "2026-11-24T12:00:00Z"},
            [("2026-11-24T12:00:00Z", "begin", ""), ("2026-11-24T12:01:00Z", "inject", ""), ("2026-11-24T12:03:00Z", "end", "")],
            {"incidents": [], "events": []},
        )
        # E2-c: DOWN confirmed after 20 s, over the 13 s bound.
        make_run(
            r, "E2-c", "2026-11-24-r1",
            {"target": "emailservice", "begin_at": "2026-11-24T13:00:00Z"},
            [("2026-11-24T13:00:00Z", "begin", ""), ("2026-11-24T13:01:00Z", "inject", ""), ("2026-11-24T13:01:50Z", "recover", "cont"), ("2026-11-24T13:03:00Z", "end", "")],
            {
                "incidents": [inc("inc-000020", "availability", "emailservice", "down", "2026-11-24T13:01:12Z", "2026-11-24T13:01:06Z",
                                  closed="2026-11-24T13:02:10Z", recovered="2026-11-24T13:01:55Z", **{"class": "unresponsive"})],
                "events": [ev("2026-11-24T13:01:12Z", "incident_opened", "inc-000020", "suspected"), ev("2026-11-24T13:01:20Z", "incident_updated", "inc-000020", "down")],
            },
        )
        # NORMAL: one hour, one incident.
        make_run(
            r, "NORMAL", "2026-11-24-r1",
            {"begin_at": "2026-11-24T14:00:00Z"},
            [("2026-11-24T14:00:00Z", "begin", ""), ("2026-11-24T15:00:00Z", "end", "")],
            {"incidents": [inc("inc-000030", "latency", "frontend", "warn", "2026-11-24T14:30:00Z", "2026-11-24T14:29:50Z", closed="2026-11-24T14:31:00Z")], "events": []},
        )
        # E5-H: an incident open before the stop is still open under the same ID in the hub-ready bundle.
        open_inc = inc("inc-000040", "availability", "emailservice", "down", "2026-11-24T16:00:30Z", "2026-11-24T16:00:25Z")
        make_run(
            r, "E5-H", "2026-11-24-r1",
            {"target": "master-3", "begin_at": "2026-11-24T16:01:00Z"},
            [
                ("2026-11-24T16:01:00Z", "begin", ""),
                ("2026-11-24T16:02:00Z", "inject", "force stop hub node"),
                ("2026-11-24T16:03:10Z", "note", "taint"),
                ("2026-11-24T16:04:20Z", "note", "hub-ready"),
                ("2026-11-24T16:08:00Z", "end", ""),
            ],
            {
                "hub_instance_id": "hub-B",
                "incidents": [open_inc, inc("inc-000041", "node", "master-3", "unreachable", "2026-11-24T16:04:40Z", "2026-11-24T16:04:35Z", closed="2026-11-24T16:06:00Z")],
                "events": [ev("2026-11-24T16:04:40Z", "incident_opened", "inc-000041", "unreachable"),
                           {"at": "2026-11-24T16:04:20Z", "type": "observer", "reason": "observer_restart", "detail": "PERSIST_GAP"}],
            },
            {"before": {"hub_instance_id": "hub-A", "incidents": [open_inc]},
             "hub-ready": {"hub_instance_id": "hub-B", "incidents": [open_inc]}},
        )

    @classmethod
    def tearDownClass(cls):
        cls.tmp.cleanup()

    def run_of(self, exp, **kw):
        return analyze(load_run(os.path.join(self.tmp.name, exp, "2026-11-24-r1")), **kw)

    def test_e2a_delays(self):
        r = self.run_of("E2-a")
        self.assertEqual(r["detect_s"], 10.0)  # DOWN at +10, not the Suspected open at +7
        self.assertEqual(r["opened_s"], 7.0)
        self.assertEqual(r["first_signal_s"], 5.0)
        self.assertEqual(r["verdict"], "상한 내")
        self.assertEqual(r["recovery_time_s"], 30.0)  # nobody acted: start = injection
        self.assertEqual(r["recovery_detect_s"], 15.0)  # closed +45 - restored +30
        # recovered_at in the bundle is the close time (+45); the event says +31.
        self.assertEqual(r["first_normal_s"], 1.0)
        self.assertEqual(r["primary"]["recovered_src"], "event")
        self.assertEqual(r["recover_ref"], "restored")
        self.assertEqual(r["primary"]["class"], "process_stopped_or_no_backend")

    def test_e2a_false_positive_candidates(self):
        r = self.run_of("E2-a")
        self.assertEqual(r["n_pre"], 1)  # redis-cart before the injection
        self.assertEqual(r["n_mismatch"], 1)  # cartservice during the run
        self.assertEqual(r["n_during"], 2)

    def test_e5_clock_correction_and_linking(self):
        r = self.run_of("E5")
        self.assertEqual(r["detect_s"], 15.0)  # unreachable at +17 on the Hub clock, offset 2 s
        self.assertEqual(r["verdict"], "상한 내")
        self.assertEqual(r["primary"]["kind"], "node")
        self.assertEqual([i["target"] for i in r["linked"]], ["cartservice"])
        self.assertEqual(r["recovery_time_s"], 40.0)  # restored +160 - recover +120
        self.assertEqual(r["first_normal_s"], 2.0)  # recovered_at 11:04:44 Hub - 2 s = 11:04:42, minus restored 11:04:40
        self.assertEqual(r["primary"]["recovered_src"], "bundle")
        self.assertEqual(r["recovery_detect_s"], 18.0)  # closed 11:05:00 Hub - 2 s offset = 11:04:58, minus restored 11:04:40
        raw = self.run_of("E5", clock_correction=False)
        self.assertEqual(raw["detect_s"], 17.0)
        self.assertEqual(raw["verdict"], "초과")

    def test_false_negative(self):
        r = self.run_of("E1")
        self.assertEqual(r["verdict"], "미탐")
        self.assertIsNone(r["detect_s"])

    def test_exceeded_bound(self):
        r = self.run_of("E2-c")
        self.assertEqual(r["detect_s"], 20.0)
        self.assertEqual(r["verdict"], "초과")
        self.assertEqual(r["recover_ref"], "recover")
        self.assertEqual(r["recovery_detect_s"], 20.0)  # closed +130 - recover +110
        self.assertEqual(r["first_normal_s"], 5.0)  # recovered 13:01:55 - recover 13:01:50

    def test_normal_hour(self):
        r = self.run_of("NORMAL")
        self.assertEqual(len(r["fp_incidents"]), 1)
        self.assertEqual(r["hours"], 1.0)

    def test_e5h_carry_over(self):
        r = self.run_of("E5-H")
        self.assertEqual(r["verdict"], "측정")
        self.assertEqual([(lb, i, n["open"]) for lb, i, n in r["carry"] if lb == "hub-ready"], [("hub-ready", "inc-000040", True)])
        self.assertIn(("before", "hub-A"), r["hub_ids"])
        self.assertIn(("hub-ready", "hub-B"), r["hub_ids"])
        self.assertEqual([m for _, m in r["notes"]], ["taint", "hub-ready"])
        self.assertEqual(r["notes"][0][0], 70.0)
        self.assertEqual(len(r["observer_events"]), 1)

    def test_e5h_pre_stop_baseline(self):
        # `begin` saw no incident; the incident was opened later and saved with
        # `bundle E5-H pre-stop`. It is the baseline, and it closed afterwards.
        open_inc = inc("inc-000050", "availability", "emailservice", "down", "2026-11-24T17:00:30Z", "2026-11-24T17:00:25Z")
        closed_inc = dict(open_inc, closed_at="2026-11-24T17:05:00Z", open=False)
        with tempfile.TemporaryDirectory() as root:
            d = make_run(
                root, "E5-H", "2026-11-24-r2",
                {"target": "master-3", "begin_at": "2026-11-24T17:00:00Z"},
                [("2026-11-24T17:00:00Z", "begin", ""), ("2026-11-24T17:02:00Z", "inject", ""), ("2026-11-24T17:08:00Z", "end", "")],
                {"hub_instance_id": "hub-B", "incidents": [closed_inc]},
                {
                    "before": {"hub_instance_id": "hub-A", "incidents": []},
                    "pre-stop": {"hub_instance_id": "hub-A", "incidents": [open_inc]},
                    "hub-ready": {"hub_instance_id": "hub-B", "incidents": [closed_inc]},
                },
            )
            r = analyze(load_run(d))
        got = [(lb, i, n["open"]) for lb, i, n in r["carry"]]
        self.assertEqual(got, [("hub-ready", "inc-000050", False), ("run", "inc-000050", False)])

    def test_real_e2a_run_2026_11_23(self):
        # The shape of the first real bundle (master-1, 2026-11-23): first failing
        # point 14.2 s after the injection mark, DOWN one second later, back to
        # suspected and up while the incident stays open as short_restart, closed
        # 71.2 s after the mark. recovered_at equals closed_at in the bundle; the
        # close event holds the engine's first normal result.
        t = "2026-11-23T13:45:15Z"
        raw = inc("inc-000024", "availability", "emailservice", "down", "2026-11-23T13:45:29.173916603Z", "2026-11-23T13:45:29.173916603Z",
                  closed="2026-11-23T13:46:26.173346754Z", recovered="2026-11-23T13:46:26.173346754Z", **{"class": "short_restart"})
        events = [
            ev("2026-11-23T13:45:29.173916603Z", "incident_opened", "inc-000024", "suspected"),
            ev("2026-11-23T13:45:30.172894136Z", "incident_updated", "inc-000024", "down"),
            ev("2026-11-23T13:45:36.173938991Z", "incident_updated", "inc-000024", "suspected"),
            ev("2026-11-23T13:45:39.173491891Z", "incident_updated", "inc-000024", "down"),
            {"at": "2026-11-23T13:46:26.173346754Z", "type": "incident_closed", "incident_id": "inc-000024", "to": "closed",
             "detail": "recovered at 2026-11-23T13:45:35Z, confirmed at 2026-11-23T13:46:26Z"},
        ]
        with tempfile.TemporaryDirectory() as root:
            d = make_run(
                root, "E2-a", "2026-11-23-r1",
                {"target": "emailservice", "begin_at": "2026-11-23T13:43:49Z", "hub_clock_offset_ms": "36"},
                [("2026-11-23T13:43:49Z", "begin", ""), (t, "inject", ""), ("2026-11-23T13:45:34Z", "restored", "new pod Ready"),
                 ("2026-11-23T13:46:37Z", "end", "")],
                {"incidents": [raw], "events": events},
            )
            r = analyze(load_run(d))
        self.assertEqual(round(r["first_signal_s"], 1), 14.1)
        self.assertEqual(round(r["detect_s"], 1), 15.1)  # the first update to down, not the second
        self.assertEqual(r["verdict"], "초과")
        self.assertEqual(round(r["recovery_time_s"], 1), 19.0)
        self.assertEqual(round(r["first_normal_s"], 1), 1.0)  # 13:45:35 - 13:45:34 (Pod Ready)
        self.assertEqual(round(r["recovery_detect_s"], 1), 52.1)

    def test_parse_variants(self):
        self.assertEqual(parse_ts("2026-11-24T10:00:00.123456789Z").microsecond, 123456)
        self.assertEqual(parse_ts("2026-11-24T11:00:00+01:00"), parse_ts("2026-11-24T10:00:00Z"))
        self.assertIsNone(parse_ts("2026-11-24"))

    def test_render(self):
        runs = find_runs([self.tmp.name])
        self.assertEqual(len(runs), 6)
        text = render([analyze(load_run(p)) for p in runs])
        self.assertIn("| E2-a | 2026-11-24-r1 | emailservice | 5.0 | 10.0 | 11 | 상한 내 | 30.0 | 1.0 | 15.0 | 2 | 1 | 1 | process_stopped_or_no_backend |", text)
        self.assertIn("| E1 | 2026-11-24-r1 | emailservice | - | - | 30 | 미탐 |", text)
        self.assertIn("| E5 | 2026-11-24-r1 | master-1 | 6.0 | 15.0 | 16 | 상한 내 | 40.0 |", text)
        self.assertIn("노드 inc-000010 아래", text)
        self.assertIn("inc-000040 -> bundle-hub-ready: 열림", text)


def self_test():
    suite = unittest.defaultTestLoader.loadTestsFromTestCase(SummaryTest)
    res = unittest.TextTestRunner(verbosity=2).run(suite)
    return 0 if res.wasSuccessful() else 1


def main(argv=None):
    ap = argparse.ArgumentParser(description="Summarise experiment record folders (TASK-013).")
    ap.add_argument("paths", nargs="*", help="a run folder, or a folder that holds runs (docs/experiments)")
    ap.add_argument("--no-clock-correction", action="store_true", help="do not shift Hub times by hub_clock_offset_ms")
    ap.add_argument("--slack", type=float, default=SLACK_S, help="seconds of tolerance around the injection time (default 5)")
    ap.add_argument("--self-test", action="store_true", help="run the built-in test on a synthetic record folder")
    a = ap.parse_args(argv)
    if a.self_test:
        return self_test()
    if not a.paths:
        ap.error("give a record folder, or --self-test")
    runs = find_runs(a.paths)
    if not runs:
        print("no record folder (a folder with a `timeline` file) under: %s" % " ".join(a.paths), file=sys.stderr)
        return 1
    results = [analyze(load_run(p), clock_correction=not a.no_clock_correction, slack=a.slack) for p in runs]
    print(render(results))
    return 0


if __name__ == "__main__":
    sys.exit(main())
