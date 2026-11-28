#!/usr/bin/env python3
"""Dashboard screenshot for the experiments (1440x900), optional (--shots).

Needs Playwright (pip install playwright; playwright install chromium). It signs
in with POST /login using HUB_TOKEN from the environment and keeps the session
cookie in memory only: the token is not in an argument list, a file or a log.

    HUB_URL=http://<node>:30080 HUB_TOKEN=... python3 shot.py --out file.png
"""
import argparse
import os
import sys


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--out", required=True)
    ap.add_argument("--settle-ms", type=int, default=2500)
    a = ap.parse_args()
    base = os.environ.get("HUB_URL", "").rstrip("/")
    token = os.environ.get("HUB_TOKEN", "")
    if not base or not token:
        print("shot: HUB_URL and HUB_TOKEN are required", file=sys.stderr)
        return 2
    try:
        from playwright.sync_api import sync_playwright
    except ImportError:
        print("shot: playwright is not installed", file=sys.stderr)
        return 2
    os.makedirs(os.path.dirname(os.path.abspath(a.out)), exist_ok=True)
    with sync_playwright() as p:
        browser = p.chromium.launch()
        try:
            ctx = browser.new_context(viewport={"width": 1440, "height": 900})
            # The cookie set by the login response stays in this context only.
            resp = ctx.request.post(base + "/login", form={"token": token})
            if resp.status >= 400:
                print("shot: login refused (HTTP %d)" % resp.status, file=sys.stderr)
                return 1
            page = ctx.new_page()
            page.goto(base + "/", wait_until="domcontentloaded")
            page.wait_for_timeout(a.settle_ms)
            page.screenshot(path=a.out)
        finally:
            browser.close()
    return 0


if __name__ == "__main__":
    sys.exit(main())
