#!/usr/bin/env python3
"""A fake Hub for the local end-to-end test (test-e2e.sh). Not used on the cluster.

It serves the /api/v1 endpoints the experiment scripts read. The incidents come
from the files the fake ssh stub writes into MOCK_DIR: for cycle N, `cycle-N-fault`
holds the injection time (ms) and `cycle-N-recover` the recovery time. An
availability incident opens 2 s after the fault and closes 3 s after the
recovery. Requires "Authorization: Bearer testtoken".

    python3 mock_hub.py PORT MOCK_DIR
"""
import glob
import json
import os
import sys
import time
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import urlparse

PORT, DIR = int(sys.argv[1]), sys.argv[2]


def iso(ms):
    t = time.gmtime(ms / 1000.0)
    return time.strftime("%Y-%m-%dT%H:%M:%S", t) + ".%03dZ" % (ms % 1000)


def now():
    return int(time.time() * 1000)


def read_int(path):
    try:
        return int(open(path).read().strip())
    except (OSError, ValueError):
        return None


def incidents():
    out = []
    for f in sorted(glob.glob(os.path.join(DIR, "cycle-*-fault"))):
        n = os.path.basename(f).split("-")[1]
        fault = read_int(f)
        rec = read_int(os.path.join(DIR, "cycle-%s-recover" % n))
        opened = fault + 2000
        if now() < opened:
            continue
        closed = rec + 3000 if rec else None
        is_open = not (closed and now() >= closed)
        inc = {"id": "mock-%s" % n, "kind": "availability", "target": "currencyservice",
               "open": is_open, "severity": "down", "max_severity": "down", "class": "unresponsive",
               "opened_at": iso(opened), "first_signal_at": iso(opened - 1000),
               "evidence": {"rule": "mock", "threshold": "mock", "actual": "mock probe timeouts"}}
        if not is_open:
            inc["recovered_at"] = iso(rec + 1000)
            inc["closed_at"] = iso(closed)
            inc["recovery_evidence"] = {"rule": "mock recovery", "actual": "2 ok"}
        out.append(inc)
    return out


class H(BaseHTTPRequestHandler):
    def log_message(self, *a):
        pass

    def do_GET(self):
        if self.headers.get("Authorization") != "Bearer testtoken":
            self.send_response(401)
            self.end_headers()
            return
        p = urlparse(self.path).path
        inc = incidents()
        if p == "/api/v1/summary":
            body = {"generated_at": iso(now()), "cluster": "mock",
                    "nodes": {"total": 3, "healthy": 3, "suspected": 0, "unreachable": 0, "unknown": 0},
                    "services": {"total": 3, "up": 3, "warn": 0, "suspected": 0, "down": 0, "unknown": 0},
                    "open_incidents": sum(1 for i in inc if i["open"]), "observer": {}}
        elif p == "/api/v1/incidents":
            body = {"generated_at": iso(now()), "since": iso(now() - 3600000),
                    "incidents": sorted(inc, key=lambda i: not i["open"])}
        elif p == "/api/v1/export":
            body = {"events": [], "incidents": inc}
        elif p in ("/api/v1/services", "/api/v1/nodes", "/api/v1/topology"):
            body = {"generated_at": iso(now()), p.rsplit("/", 1)[1]: []}
        else:
            self.send_response(404)
            self.end_headers()
            return
        data = json.dumps(body).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)


HTTPServer(("127.0.0.1", PORT), H).serve_forever()
