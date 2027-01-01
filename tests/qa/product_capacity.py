"""Bounded HTTP load for the run-owned Compose product fixture."""
import collections
import concurrent.futures
import hashlib
import http.cookiejar
import json
import math
import os
from pathlib import Path
import random
import threading
import time
import urllib.error
import urllib.request
import uuid

ADMIN = "http://127.0.0.1:18080"
PUBLIC = "http://127.0.0.1:18081"
MIX = {"public": 50, "admin": 20, "content": 5, "website": 5,
       "forms": 10, "upload": 5, "other": 5}
PAYLOAD = b"zubrium disposable capacity upload\n"


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def opener(jar=None):
    handlers = [urllib.request.ProxyHandler({}), NoRedirect()]
    if jar is not None:
        handlers.append(urllib.request.HTTPCookieProcessor(jar))
    return urllib.request.build_opener(*handlers)


def request(client, base, path, method="GET", body=None, headers=None, timeout=30):
    if base not in (ADMIN, PUBLIC) or not path.startswith("/") or path.startswith("//") or "#" in path:
        raise ValueError("invalid disposable endpoint")
    req = urllib.request.Request(base + path, data=body, headers=headers or {}, method=method)
    try:
        with client.open(req, timeout=timeout) as response:
            data = response.read(2 * 1024 * 1024 + 1)
            if len(data) > 2 * 1024 * 1024:
                raise ValueError("response exceeds capacity limit")
            return response.status, response.headers, data
    except urllib.error.HTTPError as error:
        error.close()
        return error.code, error.headers, b""


class FixtureHTTPError(RuntimeError):
    def __init__(self, status):
        self.status = status
        super().__init__(f"fixture request failed with HTTP {status}")


def expect(response, status=None):
    code, headers, body = response
    if not (code == status if status is not None else 200 <= code < 300):
        raise FixtureHTTPError(code)
    return headers, body


def json_request(client, base, path, method="GET", value=None, headers=None):
    h = dict(headers or {})
    body = None
    if value is not None:
        h["Content-Type"] = "application/json"
        body = json.dumps(value).encode()
    _, data = expect(request(client, base, path, method, body, h))
    return json.loads(data)


def identifier(value):
    parsed = uuid.UUID(value)
    if str(parsed) != value:
        raise ValueError("invalid fixture UUID")
    return value


def fixture(state, credential, form_count, upload_count):
    """Prepare a separate session or upload per measured write."""
    jar = http.cookiejar.CookieJar()
    admin = opener(jar)
    json_request(admin, ADMIN, "/api/admin/session", "POST", {"credential": credential},
                 {"Origin": ADMIN})
    csrf = next((c.value for c in jar if c.name == "zubrium_admin_csrf"), None)
    if not csrf:
        raise RuntimeError("missing CSRF cookie")
    headers = {"Origin": ADMIN, "X-CSRF-Token": csrf}
    schema_id = identifier(state["formSchemaID"])
    schema = json_request(admin, ADMIN, "/api/admin/forms/schemas/" + schema_id, headers=headers)
    run = state["runId"]
    if not run or not all(c.isalnum() or c == "-" for c in run):
        raise ValueError("invalid fixture run ID")
    submit_path = f"/capacity-{run}-submit"
    json_request(admin, ADMIN, "/api/admin/router/routes", "POST", {
        "path": submit_path, "match": "exact",
        "target": {"kind": "registered-operation", "operation_id": "public.form-submit",
                   "operation_config": {"enabled": True, "form_id": schema_id, "schema_version": schema["version"]}},
    }, {**headers, "Idempotency-Key": f"capacity-{run}-submit"})
    form_cookies, uploads = [], []
    public = opener()
    digest = hashlib.sha256(PAYLOAD).hexdigest()
    for _ in range(form_count):
        h, _ = expect(request(public, PUBLIC, state["formSessionPath"], "POST", b""), 201)
        cookie = h.get("Set-Cookie", "").split(";", 1)[0]
        if not cookie or "=" not in cookie:
            raise RuntimeError("missing public form session cookie")
        form_cookies.append(cookie)
    for _ in range(upload_count):
        upload = json_request(admin, ADMIN, "/api/files/uploads", "POST", {
            "name": f"capacity-{uuid.uuid4()}.txt", "contentType": "text/plain",
            "size": len(PAYLOAD), "sha256": digest, "groups": ["features"],
        }, {**headers, "Idempotency-Key": str(uuid.uuid4())})
        uploads.append(identifier(upload["id"]))
    cookie_request = urllib.request.Request(ADMIN + "/api/admin/session")
    jar.add_cookie_header(cookie_request)
    cookie = cookie_request.get_header("Cookie")
    if not cookie:
        raise RuntimeError("missing admin session cookie")
    return {"admin_cookie": cookie, "csrf": csrf, "submit_path": submit_path,
            "form_cookies": form_cookies, "uploads": uploads, "digest": digest}, admin, headers


def schedule(total, seed):
    block = [name for name, weight in MIX.items() for _ in range(weight)]
    rng = random.Random(seed)
    result = []
    while len(result) < total:
        rng.shuffle(block)
        result.extend(block)
    return result[:total]


def percentile(values, fraction):
    if not values:
        return None
    values = sorted(values)
    return round(values[max(0, math.ceil(len(values) * fraction) - 1)], 3)


def summarize(rows, offered, seconds):
    def stats(items, n):
        durations = [elapsed for elapsed, _ in items if elapsed is not None]
        successes = sum(ok for _, ok in items)
        errors = n - successes
        return {"offered": n, "successful": successes, "errors": errors,
                "error_rate": errors / n if n else 0, "successful_rps": successes / seconds,
                **{f"p{int(p*100)}_ms": percentile(durations, p) for p in (.5, .95, .99)}}
    by_name = collections.defaultdict(list)
    for name, elapsed, ok in rows:
        by_name[name].append((elapsed, ok))
    counts = collections.Counter(offered)
    return {"total": stats([(elapsed, ok) for _, elapsed, ok in rows], len(offered)),
            "operations": {name: stats(by_name[name], counts[name]) for name in MIX}}


def execute(state, prepared, offered, rate, seconds):
    local = threading.local()
    rows = []
    failures = collections.Counter()
    lock = threading.Lock()
    slots = threading.BoundedSemaphore(64)
    indexes = collections.Counter()
    jobs = []
    start = time.monotonic() + 1

    def send(name, index):
        begin = time.monotonic()
        ok = False
        failure = None
        try:
            if not hasattr(local, "client"):
                local.client = opener()
            client = local.client
            auth = {"Cookie": prepared["admin_cookie"], "Origin": ADMIN, "X-CSRF-Token": prepared["csrf"]}
            paths = {"public": (PUBLIC, state["routes"][0]["path"], "GET", None, {}, 200),
                     "admin": (ADMIN, "/api/admin/router/routes/" + identifier(state["routes"][0]["id"]), "GET", None, auth, 200),
                     "content": (ADMIN, "/api/admin/content/workspace?locale=en-US", "GET", None, auth, 200),
                     "website": (ADMIN, "/api/admin/snapshots/" + identifier(state["snapshotID"]), "GET", None, auth, 200),
                     "other": (ADMIN, "/api/coordinator/workflows?limit=1", "GET", None, auth, 200)}
            if name == "forms":
                args = (PUBLIC, prepared["submit_path"], "POST", b'{"values":{"message":"capacity"}}',
                        {"Cookie": prepared["form_cookies"][index], "Content-Type": "application/json",
                         "Idempotency-Key": str(uuid.uuid4())}, 201)
            elif name == "upload":
                args = (ADMIN, "/api/files/uploads/" + prepared["uploads"][index] + "/parts/1",
                        "PUT", PAYLOAD, {**auth, "Content-Type": "application/octet-stream",
                                         "X-Content-SHA256": prepared["digest"]}, 200)
            else:
                args = paths[name]
            base, path, method, body, headers, expected = args
            expect(request(client, base, path, method, body, headers), expected)
            ok = True
        except FixtureHTTPError as error:
            failure = f"http_{error.status}"
        except (OSError, ValueError, RuntimeError, KeyError, IndexError) as error:
            failure = type(error).__name__
        finally:
            elapsed = (time.monotonic() - begin) * 1000
            with lock:
                rows.append((name, elapsed, ok))
                if failure:
                    failures[(name, failure)] += 1
            slots.release()

    with concurrent.futures.ThreadPoolExecutor(max_workers=32) as pool:
        for i, name in enumerate(offered):
            delay = start + i / rate - time.monotonic()
            if delay > 0:
                time.sleep(delay)
            index = indexes[name]
            indexes[name] += 1
            if time.monotonic() - (start + i / rate) > .1:
                with lock:
                    rows.append((name, None, False))
                    failures[(name, "generator_late")] += 1
            elif slots.acquire(blocking=False):
                jobs.append(pool.submit(send, name, index))
            else:
                with lock:
                    rows.append((name, None, False))
                    failures[(name, "generator_busy")] += 1
        for job in jobs:
            job.result()
    result = summarize(rows, offered, seconds)
    result["failures"] = {f"{name}:{reason}": count for (name, reason), count in sorted(failures.items())}
    return result


def run():
    env = os.environ
    if not (env.get("GITHUB_ACTIONS") == "true" and env.get("RUNNER_ENVIRONMENT") == "github-hosted"
            and env.get("RUNNER_OS") == "Linux"):
        raise RuntimeError("capacity requires a GitHub-hosted disposable Compose runner")
    rate, seconds = int(env["WEBSITE_QA_CAPACITY_RPS"]), int(env["WEBSITE_QA_CAPACITY_SECONDS"])
    if not (1 <= rate <= 200 and 10 <= seconds <= 120):
        raise ValueError("capacity limits are 1–200 RPS and 10–120 seconds")
    workspace = Path(__file__).resolve().parents[2]
    if Path(env["GITHUB_WORKSPACE"]).resolve() != workspace:
        raise RuntimeError("capacity checkout mismatch")
    state_path = Path(env["E2E_STATE_FILE"]).resolve()
    temp = Path(env["RUNNER_TEMP"]).resolve()
    run_id = f"r255-compose-{env['GITHUB_RUN_ID']}-{env['GITHUB_RUN_ATTEMPT']}"
    if state_path.parent != temp / ("website-engine-" + run_id):
        raise RuntimeError("capacity state is outside the run-owned directory")
    state = json.loads(state_path.read_text())
    if state.get("runId") != run_id or env.get("E2E_EXPECTED_BUILD_IDENTITY") is None:
        raise RuntimeError("capacity fixture identity mismatch")
    health = request(opener(), ADMIN, "/healthz")
    if health[0] != 204 or health[1].get("X-Zubrium-Build-Identity") != env["E2E_EXPECTED_BUILD_IDENTITY"]:
        raise RuntimeError("unexpected product build identity")
    output = Path(env["WEBSITE_QA_CAPACITY_OUTPUT"])
    expected_output = workspace / "output" / "e2e" / run_id / "product-capacity.json"
    if output != expected_output or output.exists() or output.is_symlink():
        raise RuntimeError("capacity output is outside the run-owned evidence path")
    offered = schedule(rate * seconds, 1)
    counts = collections.Counter(offered)
    prepared, admin, headers = fixture(state, env["E2E_BOOTSTRAP_CREDENTIAL"], counts["forms"], counts["upload"])
    result = execute(state, prepared, offered, rate, seconds)
    # Commit only this run's prepared uploads after the measured interval.
    committed = 0
    for upload in prepared["uploads"][:counts["upload"]]:
        try:
            json_request(admin, ADMIN, "/api/files/uploads/" + upload + "/commit", "POST", {}, headers)
            committed += 1
        except (OSError, ValueError, RuntimeError):
            pass
    shard_count = env.get("WEBSITE_QA_CAPACITY_SHARDS", "")
    if shard_count and shard_count not in ("1", "2", "4", "8"):
        raise ValueError("invalid shard layout")
    result["shard_layout"] = int(shard_count) if shard_count else "single-unsharded"
    result["checkout_sha"] = env.get("GITHUB_SHA", "unknown")
    result["topology"] = "shared PostgreSQL host and CPU; namespace placement in product-shard-layout.json" if shard_count else "single database"
    result.update(run_id=run_id, rate=rate, seconds=seconds, mix=MIX, upload_commits=committed,
                  expected_upload_commits=counts["upload"], retries=0,
                  scope="steady HTTP requests; fixture preparation and upload commits excluded; shared hosted runner")
    result["pass"] = (committed == counts["upload"] and all(
        v["offered"] > 0 and v["p95_ms"] is not None and v["p99_ms"] is not None
        and v["error_rate"] <= .001 and v["p95_ms"] <= 100 and v["p99_ms"] <= 250
        for v in result["operations"].values()))
    with output.open("x") as stream:
        json.dump(result, stream, indent=2, sort_keys=True)
        stream.write("\n")
    if not result["pass"]:
        raise RuntimeError("product capacity SLO failed; inspect product-capacity.json")


if __name__ == "__main__":
    run()
