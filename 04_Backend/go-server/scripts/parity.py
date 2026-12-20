#!/usr/bin/env python3
"""Side-by-side check: the Kotlin and Go servers answer the same requests the same way.

Both servers must run against ONE database (Kotlin migrates it with Flyway, Go only checks
the version), with the same ADMIN_KEY and JWT_SECRET. Local or staging only, never production:
the script writes test events, suggestions, reports and a venue plan.

  KT=http://127.0.0.1:18082 GO=http://127.0.0.1:18083 ADMIN_KEY=... python3 scripts/parity.py

Compared: status, Content-Type and the headers clients rely on, and the body byte for byte
(after replacing generated ids and timestamps where the two servers create different rows).
"""
import hashlib
import hmac
import json
import os
import re
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
from datetime import datetime, timedelta, timezone

KT, GO, KEY = os.environ["KT"], os.environ["GO"], os.environ["ADMIN_KEY"]
HEADERS = ["content-type", "cache-control", "access-control-allow-origin", "access-control-allow-methods",
           "access-control-allow-headers", "vary", "www-authenticate", "retry-after", "x-content-type-options",
           "content-security-policy", "referrer-policy", "x-frame-options"]
results = []


def call(base, method, path, body=None, headers=None):
    data = body.encode() if isinstance(body, str) else body
    path = urllib.parse.quote(path, safe="/?&=%:,")
    req = urllib.request.Request(base + path, data=data, method=method, headers=headers or {})
    if data is not None and "Content-Type" not in (headers or {}):
        req.add_header("Content-Type", "application/json")
    try:
        with urllib.request.urlopen(req, timeout=20) as r:
            return r.status, {k.lower(): v for k, v in r.headers.items()}, r.read()
    except urllib.error.HTTPError as e:
        return e.code, {k.lower(): v for k, v in e.headers.items()}, e.read()


GENERATED = {"id", "createdAtMs", "reviewedAtMs", "resolvedAtMs", "publishedAtMs", "revision"}
_seq = [0]


def client():
    """A fresh client address per guest request, so the hourly limits do not mix up the checks."""
    _seq[0] += 1
    n = _seq[0] + int(time.time()) % 40000  # another range each run: the hourly limits outlive a run
    return {"X-Forwarded-For": f"10.0.0.1, 203.{n // 62500}.{n // 250 % 250}.{n % 250 + 1}"}


def mask(v, keys):
    if isinstance(v, dict):
        return {k: ("<masked>" if k in keys else mask(x, keys)) for k, x in v.items()}
    if isinstance(v, list):
        return [mask(x, keys) for x in v]
    return v


formats = []


def ties(v):
    """An event list: the servers must agree on the startAt sequence; order within a tie is free."""
    return isinstance(v, list) and all(isinstance(e, dict) and "startAt" in e and "id" in e for e in v)


def by_rank(rows, key):
    """A ranked list with ties: Kotlin leaves the order within a tie (and who makes the cut at the
    limit) to the planner. Same scores in the same sequence; the same rows above the lowest score."""
    scores = [r[key] for r in rows]
    low = min(scores) if scores else None
    above = sorted((json.dumps({k: v for k, v in r.items() if k != "rank"}, sort_keys=True, ensure_ascii=False)
                    for r in rows if r[key] != low))
    return {"scores": scores, "above the lowest": above}


def compare(name, method, path, body=None, headers=None, generated=False, kt_path=None, kt_body=None, also=(),
            guest=False, unordered=False, kt_headers=None, ranked=None, newest=None):
    """generated=True: each server acts on its own row; ids, timestamps and `also` keys are masked.
    kt_headers: the Kotlin request is sent as another user (one business account per user)."""
    ha = {**(kt_headers if kt_headers is not None else headers or {}), **(client() if guest else {})}
    hb = {**(headers or {}), **(client() if guest else {})}
    a = call(KT, method, kt_path or path, kt_body if kt_body is not None else body, ha)
    b = call(GO, method, path, body, hb)
    diffs = []
    if a[0] != b[0]:
        diffs.append(f"status {a[0]} vs {b[0]}")
    for h in HEADERS:
        va, vb = a[1].get(h), b[1].get(h)
        if h == "vary" and va and vb:
            va, vb = sorted(x.strip() for x in va.split(",")), sorted(x.strip() for x in vb.split(","))
        if va != vb:
            diffs.append(f"{h}: {va!r} vs {vb!r}")
    ba, bb = a[2], b[2]
    if ba != bb:
        try:
            ja, jb = json.loads(ba), json.loads(bb)
            if unordered and ties(ja) and ties(jb):
                # GET /events has no ORDER BY on either server: the rows come in heap order.
                ja, jb = sorted(ja, key=lambda e: e["id"]), sorted(jb, key=lambda e: e["id"])
            elif unordered and all(isinstance(v, list) and all(isinstance(e, dict) and "id" in e for e in v) for v in (ja, jb)):
                # A list with no defined order on the Kotlin side (the admin queues): compared as a set by id.
                ja, jb = sorted(ja, key=lambda e: e["id"]), sorted(jb, key=lambda e: e["id"])
            elif ties(ja) and ties(jb) and [e["startAt"] for e in ja] == [e["startAt"] for e in jb]:
                # Events with the same startAt have no defined order on either server (ORDER BY
                # start_at only): compare them within a tie by id. Repeated runs in one hour create ties.
                ja, jb = sorted(ja, key=lambda e: (e["startAt"], e["id"])), sorted(jb, key=lambda e: (e["startAt"], e["id"]))
            if newest and isinstance(ja, list) and isinstance(jb, list):
                # Kotlin orders by creation time only; two rows of one millisecond come in any order.
                ja, jb = sorted(ja, key=lambda e: (-newest(e["id"]), e["id"])), sorted(jb, key=lambda e: (-newest(e["id"]), e["id"]))
            if ranked and isinstance(ja, list) and isinstance(jb, list):
                ja, jb = by_rank(ja, ranked), by_rank(jb, ranked)
            if generated:
                ja, jb = mask(ja, GENERATED | set(also)), mask(jb, GENERATED | set(also))
            same = ja == jb
            if same and not generated:
                formats.append(name)  # identical JSON, whitespace only (Kotlin pretty-prints)
            if not same:
                diffs.append("JSON\n      kt: " + json.dumps(ja, ensure_ascii=False)[:700] +
                             "\n      go: " + json.dumps(jb, ensure_ascii=False)[:700])
        except ValueError:
            diffs.append(f"body\n      kt: {ba[:300]!r}\n      go: {bb[:300]!r}")
    results.append((name, diffs))
    return a, b


admin = {"X-Admin-Key": KEY}
now = datetime.now(timezone.utc).replace(minute=0, second=0, microsecond=0)
soon = (now + timedelta(days=2)).strftime("%Y-%m-%dT%H:%M:%SZ")
soon_end = (now + timedelta(days=2, hours=3)).strftime("%Y-%m-%dT%H:%M:%SZ")
until = (now + timedelta(days=44)).strftime("%Y-%m-%d")
run = str(int(time.time()))

# ---------- seed through the Kotlin server (the reference) ----------
st, _, body = call(KT, "POST", "/auth/register",
                   json.dumps({"email": f"parity{run}@example.test", "password": "parity-pass-1", "name": "Parity"}))
assert st in (200, 201), (st, body)
token = json.loads(body)["accessToken"]
refresh = json.loads(body)["refreshToken"]
auth = {"Authorization": "Bearer " + token}

rows = [{"id": f"p{run}a", "title": "Концерт", "category": "music", "lat": 51.128, "lng": 71.43, "startAt": soon,
         "place": "Филармония", "address": "ул. Кенесары, 32", "price": "от 2 500 ₸",
         "url": "https://sxodim.com/astana/event/a", "source": "sxodim.com"},
        {"id": f"p{run}b", "title": "Лекция", "category": "education", "lat": 51.09, "lng": 71.41, "startAt": soon,
         "endAt": soon_end, "price": "Бесплатно", "url": "https://example.org/b", "source": "example.org"}]
go_rows = [{**r, "id": r["id"] + "g"} for r in rows]
compare("editorial import", "POST", "/admin/api/events/import", json.dumps(go_rows), admin, kt_body=json.dumps(rows))
compare("editorial re-import updates", "POST", "/admin/api/events/import", json.dumps(go_rows), admin,
        kt_body=json.dumps(rows))

area = {"polygon": [[71.428, 51.127], [71.432, 51.127], [71.432, 51.130], [71.428, 51.130]],
        "entrances": [{"lng": 71.430, "lat": 51.127, "name": "Южный вход"}]}
event_m = {"title": "Ярмарка", "description": "Выходные", "category": "market", "startAt": soon, "endAt": soon_end,
           "location": {"lat": 51.128, "lng": 71.43, "name": "Парк"}, "presentation": "M", "area": area,
           "recurrence": {"weekdays": [6, 7], "until": until}, "price": {"type": "paid", "amount": 1500}}
a, b = compare("create event M with area and recurrence", "POST", "/events", json.dumps(event_m), auth, generated=True)
kt_event = json.loads(a[2])["id"]
go_event = json.loads(b[2])["id"]
point = {"title": "Пробежка", "category": "sport", "startAt": soon,
         "location": {"lat": 51.1, "lng": 71.4, "name": "Набережная"}, "kind": "gathering", "limit": 20,
         "joinPolicy": "approval", "venue": {"buildingId": "landmark:baiterek"}}
compare("create gathering with venue", "POST", "/events", json.dumps(point), auth, generated=True)
compare("create legacy body (pre-V17 app)", "POST", "/events",
        json.dumps({"title": "Legacy", "category": "Спорт", "startAt": soon, "location": {"lat": 51.1, "lng": 71.4}}),
        auth, generated=True)

sugg = {"title": f"Фестиваль {run}", "description": "Музыка", "category": "music", "startAt": soon, "endAt": soon_end,
        "location": {"lat": 51.128, "lng": 71.43, "name": "Двор"}, "buildingId": "landmark:mega",
        "sourceUrl": "https://example.org/fest", "contact": "@guest"}
compare("guest suggestion", "POST", "/events/suggestions", json.dumps(sugg), guest=True)
compare("guest suggestion, duplicate", "POST", "/events/suggestions", json.dumps(sugg), guest=True)
compare("guest suggestion, bot trap", "POST", "/events/suggestions", json.dumps({**sugg, "website": "x"}), guest=True)
for t in ("Одобрить-К", "Одобрить-Г", "Отклонить-К", "Отклонить-Г"):
    call(KT, "POST", "/events/suggestions", json.dumps({**sugg, "title": f"{t} {run}"}), client())
report = {"kind": "wrong_address", "lat": 51.128, "lng": 71.43, "placeTitle": "Дом", "shownAddress": "ул. 1",
          "comment": "Правильно: ул. 2", "contact": "@me", "dataRelease": "r1", "buildingId": "osm:way:123"}
compare("map report", "POST", "/map/reports", json.dumps(report), guest=True)
compare("map report, duplicate nearby", "POST", "/map/reports", json.dumps({**report, "lat": 51.12801}), guest=True)
base_lat = 50.95 + (int(run) % 1000) * 0.0004
for lat in (base_lat, base_lat + 0.001):
    call(KT, "POST", "/map/reports", json.dumps({**report, "kind": "demolished", "comment": "", "lat": lat,
                                                 "buildingId": None}), client())

# ---------- reads on the shared database: must be identical ----------
reads = [
    ("health", "/health", None), ("ready is Go-only", None, None),
    ("events", "/events", None), ("events bbox", "/events?bbox=50.9,71.1,51.4,71.9", None),
    ("events categories", "/events?categories=music,market", None), ("events price", "/events?price=free", None),
    ("events building", "/events?buildingId=landmark:baiterek", None),
    ("event by id", f"/events/{kt_event}", None), ("event unknown", "/events/00000000-0000-0000-0000-000000000000", None),
    ("my events", "/events/my", auth),
    ("admin queue", "/admin/api/events", admin), ("admin rejected", "/admin/api/events?status=rejected", admin),
    ("admin published", "/admin/api/events?status=published", admin),
    ("map report queue", "/admin/api/map-reports", admin),
    ("venue landmark", "/venues/landmark:baiterek", None), ("venue osm default", "/venues/osm:way:42", None),
    ("venue unknown landmark", "/venues/landmark:nope", None), ("venue bad id", "/venues/x", None),
    ("world manifest", "/world/manifest.json", None), ("places manifest", "/world/places-manifest.json", None),
    ("world bad asset", "/world/assets/nope.json", None),
    ("admin venues list", "/admin/api/venues", admin), ("admin venue state", "/admin/api/venues/landmark:mega", admin),
    ("admin venue unknown", "/admin/api/venues/landmark:nope", admin),
    ("admin console", "/admin", None), ("admin venues page", "/admin/venues", None),
    ("admin js", "/admin/venues.js", None), ("admin console js", "/admin/console.js", None),
    ("admin css", "/admin/venues.css", None),
]
for name, path, h in reads:
    if path:
        compare("GET " + name, "GET", path, None, h, unordered=path.startswith("/events?") or path == "/events")
st, _, manifest = call(KT, "GET", "/world/manifest.json")
asset = re.search(rb'assets/([a-f0-9]{64}\.json)', manifest)
if asset:
    compare("world asset", "GET", "/world/assets/" + asset.group(1).decode())

# ---------- errors: same status, code and message ----------
errors = [
    ("no token", "GET", "/events/my", None, None),
    ("bad token", "GET", "/events/my", None, {"Authorization": "Bearer nonsense"}),
    ("refresh token as access", "GET", "/events/my", None, {"Authorization": "Bearer " + refresh}),
    ("bad bbox", "GET", "/events?bbox=1,2", None, None),
    ("admin without key", "GET", "/admin/api/events", None, None),
    ("admin wrong key", "GET", "/admin/api/events", None, {"X-Admin-Key": "wrong"}),
    ("admin unknown status", "GET", "/admin/api/events?status=all", None, admin),
    ("reports unknown status", "GET", "/admin/api/map-reports?status=x", None, admin),
    ("suggestion bad json", "POST", "/events/suggestions", "{bad", None),
    ("suggestion casino", "POST", "/events/suggestions", json.dumps({**sugg, "category": "casino"}), None),
    ("suggestion almaty", "POST", "/events/suggestions",
     json.dumps({**sugg, "title": "Алматы", "location": {"lat": 43.2, "lng": 76.9}}), None),
    ("suggestion past", "POST", "/events/suggestions",
     json.dumps({**sugg, "title": "Прошло", "startAt": "2020-01-01T10:00:00Z", "endAt": "2020-01-01T12:00:00Z"}), None),
    ("suggestion too large", "POST", "/events/suggestions", json.dumps({**sugg, "description": "x" * 20000}), None),
    ("create invalid coords", "POST", "/events", json.dumps({**point, "location": {"lat": 91, "lng": 71}}), auth),
    ("create scene L", "POST", "/events", json.dumps({**event_m, "presentation": "L", "sceneTemplate": "concert"}), auth),
    ("create unknown building", "POST", "/events", json.dumps({**point, "venue": {"buildingId": "osm:way:404404"}}), auth),
    ("create bad json", "POST", "/events", "{bad", auth),
    ("report bad kind", "POST", "/map/reports", json.dumps({**report, "kind": "x"}), None),
    ("report almaty", "POST", "/map/reports", json.dumps({**report, "lat": 43.2, "lng": 76.9}), None),
    ("report bad json", "POST", "/map/reports", "{bad", None),
    ("review bad decision", "POST", f"/admin/events/{kt_event}/review", json.dumps({"decision": "maybe"}), admin),
    ("review not pending", "POST", f"/admin/events/{kt_event}/review", json.dumps({"decision": "approved"}), admin),
    ("signal bad type", "POST", f"/events/{kt_event}/signals/like", None, auth),
    ("patch stranger event", "PATCH", "/events/00000000-0000-0000-0000-000000000000", json.dumps(point), auth),
    ("delete unknown", "DELETE", "/events/00000000-0000-0000-0000-000000000000", None, auth),
    ("plan save wrong type", "PUT", "/admin/api/venues/landmark:mega/draft", "x", {**admin, "Content-Type": "text/plain"}),
    ("plan save bad json", "PUT", "/admin/api/venues/landmark:mega/draft", "{bad", admin),
    ("plan publish nothing", "POST", "/admin/api/venues/landmark:mega/publications", json.dumps({"expectedVersion": 7}), admin),
    ("unknown route", "GET", "/nope", None, None),
    ("CORS preflight", "OPTIONS", "/events", None,
     {"Origin": "https://example.com", "Access-Control-Request-Method": "POST",
      "Access-Control-Request-Headers": "content-type,authorization"}),
    ("CORS simple", "GET", "/health", None, {"Origin": "https://example.com"}),
    ("world CORS null origin", "GET", "/world/manifest.json", None, {"Origin": "null"}),
]
for name, method, path, body, h in errors:
    compare("ERR " + name, method, path, body, h, guest=True, generated=name == "create unknown building")

# ---------- writes on existing rows: Kotlin acts on one, Go on its twin ----------
pending = json.loads(call(KT, "GET", "/admin/api/events", None, admin)[2])
by_title = {e["title"]: e["id"] for e in pending}
compare("approve suggestion", "POST", f"/admin/events/{by_title[f'Одобрить-Г {run}']}/review",
        json.dumps({"decision": "approved"}), admin, generated=True, also=["title"],
        kt_path=f"/admin/events/{by_title[f'Одобрить-К {run}']}/review")
compare("reject suggestion with reason", "POST", f"/admin/events/{by_title[f'Отклонить-Г {run}']}/review",
        json.dumps({"decision": "rejected", "reason": "дубль"}), admin, generated=True, also=["title"],
        kt_path=f"/admin/events/{by_title[f'Отклонить-К {run}']}/review")
renamed = {k: v for k, v in event_m.items() if k not in ("presentation", "area", "recurrence")}
renamed["title"] = "Ярмарка выходного дня"
compare("patch from an old app keeps the territory", "PATCH", f"/events/{go_event}", json.dumps(renamed), auth,
        generated=True, kt_path=f"/events/{kt_event}")
compare("signal confirm", "POST", f"/events/{go_event}/signals/confirm", None, auth,
        kt_path=f"/events/{kt_event}/signals/confirm")
compare("join open event", "POST", f"/events/{go_event}/join", json.dumps({"message": "hi"}), auth,
        kt_path=f"/events/{kt_event}/join")
reports = [r for r in json.loads(call(KT, "GET", "/admin/api/map-reports", None, admin)[2]) if r["kind"] == "demolished" and abs(r["lat"] - base_lat) < 0.002]
compare("resolve report", "POST", f"/admin/map-reports/{reports[1]['id']}/resolve",
        json.dumps({"decision": "fixed", "reason": "ok"}), admin, generated=True, also=["lat"],
        kt_path=f"/admin/map-reports/{reports[0]['id']}/resolve")
compare("reads after the writes", "GET", "/events", None, None, unordered=True)
compare("my events after the writes", "GET", "/events/my", None, auth)
compare("delete own event", "DELETE", f"/events/{go_event}", None, auth, kt_path=f"/events/{kt_event}")

# ---------- accounts, profile, feed, organizers, ratings (phase 2a) ----------
# An organizer row has no API: with PARITY_PSQL (a psql connection string to the shared database)
# one is inserted; without it the organizer checks compare two 404s.
org = f"org{run}"
if os.environ.get("PARITY_PSQL"):
    import subprocess
    subprocess.run(["psql", os.environ["PARITY_PSQL"], "-qc",
                    f"INSERT INTO organizers (id, name, bio) VALUES ('{org}', 'Джаз-клуб {run}', '')"], check=True)

email = f"acc{run}@example.test"
tok_keys = ("accessToken", "refreshToken")
compare("register", "POST", "/auth/register", json.dumps({"email": email + ".go", "password": "secret-1"}),
        kt_body=json.dumps({"email": email, "password": "secret-1"}), generated=True, also=tok_keys)
compare("register duplicate", "POST", "/auth/register", json.dumps({"email": email, "password": "secret-1"}))
compare("register bad email", "POST", "/auth/register", json.dumps({"email": "nope", "password": "secret-1"}))
compare("register short password", "POST", "/auth/register", json.dumps({"email": "x" + email, "password": "12345"}))
# The Go server logs in to an account the Kotlin server created: jBCrypt hashes are read by Go.
a, b = compare("login (Kotlin-made account)", "POST", "/auth/login",
               json.dumps({"email": " " + email + " ", "password": "secret-1"}), generated=True, also=tok_keys)
kt_session, go_session = json.loads(a[2]), json.loads(b[2])
compare("login wrong password", "POST", "/auth/login", json.dumps({"email": email, "password": "wrong-1"}))
compare("login unknown email", "POST", "/auth/login", json.dumps({"email": "no" + email, "password": "secret-1"}))
compare("ERR login missing password", "POST", "/auth/login", json.dumps({"email": email}))
# Each server rotates a refresh token the other one issued (one table of hashes).
a, b = compare("refresh (cross-issued)", "POST", "/auth/refresh",
               json.dumps({"refreshToken": kt_session["refreshToken"]}), generated=True, also=tok_keys,
               kt_body=json.dumps({"refreshToken": go_session["refreshToken"]}))
compare("refresh reuse is refused", "POST", "/auth/refresh", json.dumps({"refreshToken": kt_session["refreshToken"]}),
        kt_body=json.dumps({"refreshToken": go_session["refreshToken"]}))
compare("refresh junk", "POST", "/auth/refresh", json.dumps({"refreshToken": "junk"}))
compare("logout", "POST", "/auth/logout", json.dumps({"refreshToken": json.loads(b[2])["refreshToken"]}),
        kt_body=json.dumps({"refreshToken": json.loads(a[2])["refreshToken"]}))
compare("password forgot stub", "POST", "/auth/password/forgot", "{}")
compare("password reset stub", "POST", "/auth/password/reset", "{}")
me = {"Authorization": "Bearer " + kt_session["accessToken"]}
compare("interests", "POST", "/auth/interests", json.dumps({"interests": ["музыка", " ", "еда"]}), me)
compare("interests without token", "POST", "/auth/interests", json.dumps({"interests": []}))

compare("GET /users/me", "GET", "/users/me", None, me)
compare("PATCH /users/me", "PATCH", "/users/me", json.dumps({"displayName": "  Дина ", "bio": " Люблю джаз "}), me)
compare("PATCH /users/me blank name", "PATCH", "/users/me", json.dumps({"displayName": "   "}), me)
compare("PATCH /users/me empty", "PATCH", "/users/me", "{}", me)
compare("/users/me without token", "GET", "/users/me", None)

rate = json.dumps({"value": 4, "review": "Хорошо", "tags": [" звук ", ""]})
compare("rate", "POST", f"/events/{go_event}/rating", rate, me, kt_path=f"/events/{kt_event}/rating")
compare("rate again (upsert)", "POST", f"/events/{go_event}/rating", json.dumps({"value": 5}), me,
        kt_path=f"/events/{kt_event}/rating")
compare("rate bad value", "POST", f"/events/{kt_event}/rating", json.dumps({"value": 9}), me)
compare("rate unknown event", "POST", "/events/nope/rating", json.dumps({"value": 3}), me)
compare("ratings", "GET", f"/events/{go_event}/ratings", None, kt_path=f"/events/{kt_event}/ratings")
compare("participants was", "GET", f"/events/{go_event}/participants?type=was", None,
        kt_path=f"/events/{kt_event}/participants?type=was")
compare("participants going (default)", "GET", f"/events/{kt_event}/participants", None)
compare("history", "GET", "/users/me/history", None, me)
compare("someone else's history", "GET", "/users/someone/history", None, me)
compare("rated event cache", "GET", f"/events/{go_event}", None, kt_path=f"/events/{kt_event}", generated=True)

compare("organizer", "GET", f"/organizers/{org}", None)
compare("organizer unknown", "GET", "/organizers/nope", None)
compare("organizer events", "GET", f"/organizers/{org}/events", None)
compare("subscribe", "POST", f"/organizers/{org}/subscribe", None, me)
compare("subscribe unknown", "POST", "/organizers/nope/subscribe", None, me)
compare("subscriptions", "GET", "/subscriptions", None, me)
compare("subscriptions people tab", "GET", "/subscriptions?tab=people", None, me)
compare("organizer after subscribe", "GET", f"/organizers/{org}", None)
compare("feed", "GET", "/feed", None, me)
compare("unsubscribe", "DELETE", f"/organizers/{org}/subscribe", None, me)
compare("notifications", "GET", "/notifications", None, me)
compare("notifications read-all", "POST", "/notifications/read-all", None, me)
compare("subscription requests", "GET", "/subscription-requests", None, me)
compare("approve unknown request", "POST", "/subscription-requests/nope/approve", None, me)
compare("reject unknown request", "POST", "/subscription-requests/nope/reject", None, me)
for q in (f"/search?q=Концерт", "/search?q=К", f"/search?q=Джаз-клуб%20{run}&type=organizers",
          "/search?q=Дина&type=people", "/search?q=musi&type=genres", "/search"):
    compare("search " + q.split("?")[-1], "GET", q, None)

# ---------- comments, likes, bell, attendance, tickets (phase 2b) ----------
# Twin events made by the parity user (the organizer); the account above is the visitor.
paid_ev = {"title": f"Опера {run}", "category": "music", "startAt": soon, "endAt": soon_end,
           "location": {"lat": 51.128, "lng": 71.43, "name": "Театр"}, "price": {"type": "paid", "amount": 2500}}
free_ev = {**paid_ev, "title": f"Пикник {run}", "price": {"type": "free"}}
twins = {}
for name, ev in (("paid", paid_ev), ("free", free_ev)):
    a = call(KT, "POST", "/events", json.dumps(ev), auth)
    b = call(GO, "POST", "/events", json.dumps(ev), auth)
    twins[name] = (json.loads(a[2])["id"], json.loads(b[2])["id"])
kp, gp = twins["paid"]
kf, gf = twins["free"]
comment_keys = ("eventId", "parentId")
a, b = compare("comment", "POST", f"/events/{gf}/comments", json.dumps({"body": "  Круто  "}), me,
               kt_path=f"/events/{kf}/comments", generated=True, also=comment_keys)
kc, gc = json.loads(a[2])["id"], json.loads(b[2])["id"]
compare("comment reply", "POST", f"/events/{gf}/comments", json.dumps({"body": "Да", "parentId": gc}), me,
        kt_path=f"/events/{kf}/comments", kt_body=json.dumps({"body": "Да", "parentId": kc}), generated=True,
        also=comment_keys)
compare("comment empty", "POST", f"/events/{kf}/comments", json.dumps({"body": "   "}), me)
compare("comment too long", "POST", f"/events/{kf}/comments", json.dumps({"body": "я" * 2001}), me)
compare("comment without token", "POST", f"/events/{kf}/comments", json.dumps({"body": "x"}))
compare("comment on unknown event", "POST", "/events/nope/comments", json.dumps({"body": "x"}), me)
compare("bell on unknown event", "POST", "/events/nope/remind", None, me)
compare("like", "POST", f"/comments/{gc}/like", None, me, kt_path=f"/comments/{kc}/like")
compare("like unknown", "POST", "/comments/nope/like", None, me)
compare("comments (viewer)", "GET", f"/events/{gf}/comments", None, me, kt_path=f"/events/{kf}/comments",
        generated=True, also=comment_keys)
compare("comments (guest)", "GET", f"/events/{gf}/comments", None, kt_path=f"/events/{kf}/comments",
        generated=True, also=comment_keys)
compare("unlike", "POST", f"/comments/{gc}/like", None, me, kt_path=f"/comments/{kc}/like")
compare("bell on", "POST", f"/events/{gf}/remind", None, me, kt_path=f"/events/{kf}/remind")
compare("bell off", "POST", f"/events/{gf}/remind", None, me, kt_path=f"/events/{kf}/remind")
compare("attend going", "POST", f"/events/{gf}/attend", json.dumps({"action": "going"}), me,
        kt_path=f"/events/{kf}/attend")
compare("event after going", "GET", f"/events/{gf}", None, kt_path=f"/events/{kf}", generated=True,
        also=("title", "organizerId"))
compare("attend paid", "POST", f"/events/{kp}/attend", json.dumps({"action": "going"}), me)
compare("attend here, not live", "POST", f"/events/{kf}/attend", json.dumps({"action": "here", "lat": 51.1, "lng": 71.4}), me)
compare("attend bad action", "POST", f"/events/{kf}/attend", json.dumps({"action": "dance"}), me)
compare("attend unknown event", "POST", "/events/nope/attend", json.dumps({"action": "going"}), me)
compare("attend cancel", "POST", f"/events/{gf}/attend", json.dumps({"action": "cancel"}), me,
        kt_path=f"/events/{kf}/attend")
compare("ticket status, none", "GET", f"/events/{kp}/ticket", None, me)
ticket_keys = ("orderId", "eventId", "eventTitle", "ownerUserId")
compare("purchase with guests", "POST", f"/events/{gp}/tickets/purchase",
        json.dumps({"guests": [{}, {"userId": " "}]}), me, kt_path=f"/events/{kp}/tickets/purchase",
        generated=True, also=ticket_keys)
compare("purchase free", "POST", f"/events/{kf}/tickets/purchase", "{}", me)
compare("purchase too many", "POST", f"/events/{kp}/tickets/purchase", json.dumps({"guests": [{}] * 10}), me)
compare("purchase unknown", "POST", "/events/nope/tickets/purchase", "{}", me)
compare("quick purchase", "POST", f"/events/{gp}/purchase", None, me, kt_path=f"/events/{kp}/purchase")
compare("quick purchase free", "POST", f"/events/{kf}/purchase", None, me)
compare("ticket status, paid", "GET", f"/events/{gp}/ticket", None, me, kt_path=f"/events/{kp}/ticket")
compare("my tickets", "GET", "/tickets/my", None, me, generated=True, also=ticket_keys)
st, _, mine = call(KT, "GET", "/tickets/my", None, me)
mine = json.loads(mine)
kt_t = next(t for t in mine if t["eventId"] == kp)
go_t = next(t for t in mine if t["eventId"] == gp)
kq = json.loads(call(KT, "GET", f"/tickets/{kt_t['id']}/qr", None, me)[2])["qrSecret"]
gq = json.loads(call(GO, "GET", f"/tickets/{go_t['id']}/qr", None, me)[2])["qrSecret"]
compare("qr of someone else's ticket", "GET", f"/tickets/{kt_t['id']}/qr", None, auth)
compare("qr unknown", "GET", "/tickets/nope/qr", None, me)
compare("checkin by the buyer", "POST", f"/tickets/{kt_t['id']}/checkin", json.dumps({"qrSecret": kq}), me)
compare("checkin wrong qr", "POST", f"/tickets/{kt_t['id']}/checkin", json.dumps({"qrSecret": "x"}), auth)
compare("checkin", "POST", f"/tickets/{go_t['id']}/checkin", json.dumps({"qrSecret": gq}), auth,
        kt_path=f"/tickets/{kt_t['id']}/checkin", kt_body=json.dumps({"qrSecret": kq}), generated=True,
        also=ticket_keys)
compare("checkin twice", "POST", f"/tickets/{go_t['id']}/checkin", json.dumps({"qrSecret": gq}), auth,
        kt_path=f"/tickets/{kt_t['id']}/checkin", kt_body=json.dumps({"qrSecret": kq}))
compare("paid event after purchase", "GET", f"/events/{gp}", None, kt_path=f"/events/{kp}", generated=True,
        also=("title", "organizerId"))
compare("notifications after purchase", "GET", "/notifications", None, me, generated=True)

# ---------- business accounts, pin animations, promo quests (phase 2b) ----------
# One business account per user: the Kotlin twin belongs to bk, the Go twin to bg.
def session(tag):
    st, _, body = call(KT, "POST", "/auth/register",
                       json.dumps({"email": f"{tag}{run}@example.test", "password": "secret-1", "name": tag}))
    assert st in (200, 201), (st, body)
    return {"Authorization": "Bearer " + json.loads(body)["accessToken"]}


bk, bg = session("bizkt"), session("bizgo")
cat = f"cafe{run}"
apply = {"bin": " 123456789012 ", "legalName": " ТОО Кофе ", "brandName": f" Кофейня {run} ", "category": cat,
         "phone": "+7 700 000 00 00", "documents": [{"kind": "registration", "fileUrl": "https://example.test/r.pdf"}]}
compare("business me, none", "GET", "/business/me", None, bg, kt_headers=bk)
compare("business animations, none", "GET", "/business/animations", None, bg, kt_headers=bk)
compare("business pin, none", "PATCH", "/business/pin", json.dumps({"pinColor": "#000000"}), bg, kt_headers=bk)
compare("business apply bad bin", "POST", "/business/apply", json.dumps({**apply, "bin": "12345"}), bg, kt_headers=bk)
compare("business apply blank brand", "POST", "/business/apply", json.dumps({**apply, "brandName": " "}), bg, kt_headers=bk)
compare("business apply blank category", "POST", "/business/apply", json.dumps({**apply, "category": ""}), bg, kt_headers=bk)
compare("ERR business apply missing fields", "POST", "/business/apply", json.dumps({"bin": "123456789012"}), bg, kt_headers=bk)
compare("business apply without token", "POST", "/business/apply", json.dumps(apply))
a, b = compare("business apply", "POST", "/business/apply", json.dumps(apply), bg, kt_headers=bk, generated=True)
kb, gb = json.loads(a[2])["id"], json.loads(b[2])["id"]
compare("business apply while pending", "POST", "/business/apply", json.dumps(apply), bg, kt_headers=bk)
compare("business me", "GET", "/business/me", None, bg, kt_headers=bk, generated=True)
compare("business review without key", "POST", f"/admin/business/{kb}/review", json.dumps({"decision": "approved"}))
compare("business review bad decision", "POST", f"/admin/business/{kb}/review", json.dumps({"decision": "maybe"}), admin)
compare("business review blank reason", "POST", f"/admin/business/{kb}/review",
        json.dumps({"decision": "rejected", "reason": "  "}), admin)
compare("business review long reason", "POST", f"/admin/business/{kb}/review",
        json.dumps({"decision": "rejected", "reason": "я" * 1001}), admin)
compare("business review unknown", "POST", "/admin/business/nope/review", json.dumps({"decision": "approved"}), admin)
compare("business reject", "POST", f"/admin/business/{gb}/review",
        json.dumps({"decision": "rejected", "reason": " Нет лицензии "}), admin, kt_path=f"/admin/business/{kb}/review",
        generated=True)
compare("business re-apply after rejection", "POST", "/business/apply", json.dumps({**apply, "category": cat}), bg,
        kt_headers=bk, generated=True)
compare("business approve", "POST", f"/admin/business/{gb}/review", json.dumps({"decision": "approved", "reason": "ok"}),
        admin, kt_path=f"/admin/business/{kb}/review", generated=True)
compare("business apply when approved", "POST", "/business/apply", json.dumps(apply), bg, kt_headers=bk)
compare("animation add without key", "POST", "/admin/animation-sets",
        json.dumps({"category": cat, "name": "x", "lottieKey": "x"}))
compare("animation add", "POST", "/admin/animation-sets",
        json.dumps({"category": f"club{run}", "name": "Диско", "lottieKey": "lottie/disco"}), admin, generated=True)
anim = json.loads(call(KT, "POST", "/admin/animation-sets",
                       json.dumps({"category": cat, "name": "Пар", "lottieKey": "lottie/steam"}), admin)[2])["id"]
other = json.loads(call(KT, "POST", "/admin/animation-sets",
                        json.dumps({"category": f"club{run}", "name": "Огни", "lottieKey": "lottie/lights"}), admin)[2])["id"]
compare("business animations", "GET", "/business/animations", None, bg, kt_headers=bk)
compare("pin bad colour", "PATCH", "/business/pin", json.dumps({"pinColor": "red"}), bg, kt_headers=bk)
compare("pin unknown animation", "PATCH", "/business/pin", json.dumps({"animationId": "nope"}), bg, kt_headers=bk)
compare("pin other category", "PATCH", "/business/pin", json.dumps({"animationId": other}), bg, kt_headers=bk)
compare("pin", "PATCH", "/business/pin", json.dumps({"pinColor": "#12aB3c", "animationId": anim}), bg, kt_headers=bk,
        generated=True)
compare("pin logo keeps the rest", "PATCH", "/business/pin", json.dumps({"logoUrl": "https://example.test/l.png"}), bg,
        kt_headers=bk, generated=True)

lat, lng = 51.1605 + (int(run) % 1000) / 1e6, 71.4704
quest = {"title": f" Кофейный путь {run} ", "emoji": "☕", "orderedChain": True, "prizeTitle": " Капучино ",
         "prizeCount": 50, "points": [{"lat": lat, "lng": lng, "placeName": "Вход", "condition": "geo"},
                                      {"lat": lat + 0.001, "lng": lng, "condition": "purchase"}]}
compare("quest by a visitor", "POST", "/quests", json.dumps(quest), me)
compare("quest no points", "POST", "/quests", json.dumps({**quest, "points": []}), bg, kt_headers=bk)
compare("quest bad condition", "POST", "/quests",
        json.dumps({**quest, "points": [{"lat": lat, "lng": lng, "condition": "dance"}]}), bg, kt_headers=bk)
compare("quest blank title", "POST", "/quests", json.dumps({**quest, "title": " "}), bg, kt_headers=bk)
compare("ERR quest missing points", "POST", "/quests", json.dumps({"title": "x", "prizeTitle": "y"}), bg, kt_headers=bk)
a, b = compare("quest create", "POST", "/quests", json.dumps(quest), bg, kt_headers=bk, generated=True,
               also=("businessBrand",))
kq_, gq_ = json.loads(a[2]), json.loads(b[2])
kqid, gqid = kq_["id"], gq_["id"]
(kp1, kp2), (gp1, gp2) = [p["id"] for p in kq_["points"]], [p["id"] for p in gq_["points"]]
compare("quest unknown", "GET", "/quests/nope", None)
compare("quest (guest)", "GET", f"/quests/{gqid}", None, kt_path=f"/quests/{kqid}", generated=True, also=("businessBrand",))
compare("quest checkin before review", "POST", f"/quests/{gqid}/points/{gp1}/checkin", json.dumps({"lat": lat, "lng": lng}),
        me, kt_path=f"/quests/{kqid}/points/{kp1}/checkin")
compare("quest review without key", "POST", f"/admin/quests/{kqid}/review", json.dumps({"decision": "approved"}))
compare("quest review bad decision", "POST", f"/admin/quests/{kqid}/review", json.dumps({"decision": "maybe"}), admin)
compare("quest review unknown", "POST", "/admin/quests/nope/review", json.dumps({"decision": "approved"}), admin)
compare("quest approve", "POST", f"/admin/quests/{gqid}/review", json.dumps({"decision": "approved"}), admin,
        kt_path=f"/admin/quests/{kqid}/review", generated=True, also=("businessBrand",))
# The console's moderation queues: both servers read the same rows (Kotlin in heap order, Go oldest first).
for st in ("", "?status=pending", "?status=approved", "?status=rejected", "?status=", "?status=nope"):
    compare(f"admin businesses {st or 'default'}", "GET", f"/admin/api/business{st}", None, admin, unordered=True)
for st in ("", "?status=active", "?status=rejected", "?status=bogus"):
    compare(f"admin quests {st or 'default'}", "GET", f"/admin/api/quests{st}", None, admin, unordered=True)
compare("admin businesses without key", "GET", "/admin/api/business", None)
compare("admin quests wrong key", "GET", "/admin/api/quests", None, {"X-Admin-Key": "wrong"})
box = f"{lat - 0.0005},{lng - 0.0005},{lat + 0.0005},{lng + 0.0005}"
compare("quests nearby", "GET", f"/quests/nearby?bbox={box}", None)
compare("quests nearby, bad bbox", "GET", "/quests/nearby?bbox=1,2,x", None)
compare("receipt code by a stranger", "GET", f"/quests/{kqid}/points/{kp2}/receipt-code", None, me)
compare("receipt code unknown point", "GET", f"/quests/{gqid}/points/nope/receipt-code", None, bg,
        kt_path=f"/quests/{kqid}/points/nope/receipt-code", kt_headers=bk)
a, b = compare("receipt code", "GET", f"/quests/{gqid}/points/{gp2}/receipt-code", None, bg,
               kt_path=f"/quests/{kqid}/points/{kp2}/receipt-code", kt_headers=bk, generated=True, also=("code",))
kcode, gcode = json.loads(a[2])["code"], json.loads(b[2])["code"]
want = [hmac.new(KEY.encode(), p.encode(), hashlib.sha256).hexdigest()[:16] for p in (kp2, gp2)]
results.append(("receipt code = HMAC-SHA256(point, ADMIN_KEY)[:16] on both",
                [] if [kcode, gcode] == want else [f"codes {kcode}/{gcode} vs {want}"]))
ck = lambda name, pk, pg, body: compare(name, "POST", f"/quests/{gqid}/points/{pg}/checkin", json.dumps(body), me,
                                        kt_path=f"/quests/{kqid}/points/{pk}/checkin")
ck("quest checkin chain locked", kp2, gp2, {"qrPayload": "x"})
ck("quest checkin no geo", kp1, gp1, {})
ck("quest checkin too far", kp1, gp1, {"lat": lat + 0.01, "lng": lng})
ck("quest checkin unknown point", "nope", "nope", {})
ck("quest checkin geo", kp1, gp1, {"lat": lat + 0.0001, "lng": lng})
ck("quest checkin twice", kp1, gp1, {"lat": lat, "lng": lng})
ck("quest checkin no qr", kp2, gp2, {})
ck("quest checkin wrong qr", kp2, gp2, {"qrPayload": "0000000000000000"})
compare("quest checkin finish", "POST", f"/quests/{gqid}/points/{gp2}/checkin", json.dumps({"qrPayload": gcode}), me,
        kt_path=f"/quests/{kqid}/points/{kp2}/checkin", kt_body=json.dumps({"qrPayload": kcode}), generated=True,
        also=("prizeQr",))
ck("quest checkin after the finish", kp1, gp1, {"lat": lat, "lng": lng})
compare("quest (player)", "GET", f"/quests/{gqid}", None, me, kt_path=f"/quests/{kqid}", generated=True,
        also=("businessBrand", "myPrizeQr"))
compare("quests nearby (player)", "GET", f"/quests/nearby?bbox={box}", None, me)
compare("notifications after quests", "GET", "/notifications", None, me, generated=True)

# ---------- friends, shared locations, invitations and RSVP (phase 2b) ----------
def person(tag, name):
    st, _, body = call(KT, "POST", "/auth/register",
                       json.dumps({"email": f"{tag}{run}@example.test", "password": "secret-1", "name": name}))
    assert st in (200, 201), (st, body)
    j = json.loads(body)
    return {"Authorization": "Bearer " + j["accessToken"]}, j["user"]["id"]


(fak, fak_id), (fbk, fbk_id) = person("fak", "Аня"), person("fbk", "Боря")
(fag, fag_id), (fbg, fbg_id) = person("fag", "Аня"), person("fbg", "Боря")
twin = lambda name, method, path_g, path_k, body_g=None, body_k=None, h_g=None, h_k=None, **kw: compare(
    name, method, path_g, body_g, h_g, kt_path=path_k, kt_body=body_k, kt_headers=h_k, **kw)
compare("friends, none", "GET", "/friends", None, fag, kt_headers=fak)
compare("friend request self", "POST", "/friends/request", json.dumps({"userId": fak_id}), fak)
compare("friend request blank", "POST", "/friends/request", json.dumps({"userId": " "}), fak)
compare("friend request without token", "POST", "/friends/request", json.dumps({"userId": fbk_id}))
compare("friend request unknown user", "POST", "/friends/request", json.dumps({"userId": "nope"}), fak)
compare("ERR friend request missing user", "POST", "/friends/request", "{}", fak)
twin("friend request", "POST", "/friends/request", "/friends/request", json.dumps({"userId": fbg_id}),
     json.dumps({"userId": fbk_id}), fag, fak)
twin("friend request back is already", "POST", "/friends/request", "/friends/request", json.dumps({"userId": fag_id}),
     json.dumps({"userId": fak_id}), fbg, fbk)
twin("friends, pending out", "GET", "/friends", "/friends", h_g=fag, h_k=fak, generated=True, also=("userId",))
twin("friends, pending in", "GET", "/friends", "/friends", h_g=fbg, h_k=fbk, generated=True, also=("userId",))
twin("friend respond by the sender", "POST", "/friends/respond", "/friends/respond",
     json.dumps({"userId": fbg_id, "accept": True}), json.dumps({"userId": fbk_id, "accept": True}), fag, fak)
twin("wave before accepting", "POST", f"/friends/{fbg_id}/wave", f"/friends/{fbk_id}/wave", h_g=fag, h_k=fak)
twin("friend accept", "POST", "/friends/respond", "/friends/respond",
     json.dumps({"userId": fag_id, "accept": True}), json.dumps({"userId": fak_id, "accept": True}), fbg, fbk)
twin("friend accept twice", "POST", "/friends/respond", "/friends/respond",
     json.dumps({"userId": fag_id, "accept": True}), json.dumps({"userId": fak_id, "accept": True}), fbg, fbk)
twin("friends, accepted", "GET", "/friends", "/friends", h_g=fag, h_k=fak, generated=True, also=("userId",))
twin("wave", "POST", f"/friends/{fbg_id}/wave", f"/friends/{fbk_id}/wave", h_g=fag, h_k=fak)
twin("notifications after wave", "GET", "/notifications", "/notifications", h_g=fbg, h_k=fbk, generated=True)
twin("share location", "POST", "/friends/location", "/friends/location", json.dumps({"lat": 51.1, "lng": 71.4}),
     json.dumps({"lat": 51.1, "lng": 71.4}), fbg, fbk)
compare("ERR share location without lng", "POST", "/friends/location", json.dumps({"lat": 51.1}), fbk)
twin("friend locations", "GET", "/friends/locations", "/friends/locations", h_g=fag, h_k=fak, generated=True,
     also=("userId",))
twin("stop sharing", "DELETE", "/friends/location", "/friends/location", h_g=fbg, h_k=fbk)
twin("friend locations after stop", "GET", "/friends/locations", "/friends/locations", h_g=fag, h_k=fak)
call(KT, "POST", f"/events/{kf}/attend", json.dumps({"action": "going"}), fbk)
call(GO, "POST", f"/events/{gf}/attend", json.dumps({"action": "going"}), fbg)
twin("friends going", "GET", f"/events/{gf}/friends-going", f"/events/{kf}/friends-going", h_g=fag, h_k=fak)
compare("friends going without token", "GET", f"/events/{kf}/friends-going", None)

inv_keys = ("eventId", "userId", "link")
compare("invitation unknown event", "POST", "/invitations", json.dumps({"eventId": "nope"}), auth)
compare("invitation by a stranger", "POST", "/invitations", json.dumps({"eventId": kf}), me)
compare("invitation without guests or link", "POST", "/invitations", json.dumps({"eventId": kp, "allowLink": False}), auth)
compare("ERR invitation missing event", "POST", "/invitations", "{}", auth)
compare("invitation unknown guest", "POST", "/invitations", json.dumps({"eventId": kp, "guestUserIds": ["nope"]}), auth)
a, b = twin("invitation", "POST", "/invitations", "/invitations",
            json.dumps({"eventId": gf, "templateId": " ", "guestUserIds": [fbg_id, fbg_id]}),
            json.dumps({"eventId": kf, "templateId": " ", "guestUserIds": [fbk_id, fbk_id]}), auth, auth,
            generated=True, also=inv_keys)
ki, gi = json.loads(a[2]), json.loads(b[2])
ktok, gtok = ki["link"][3:], gi["link"][3:]
twin("invitation already exists", "POST", "/invitations", "/invitations", json.dumps({"eventId": gf}),
     json.dumps({"eventId": kf}), auth, auth)
twin("invitation card for a guest", "GET", f"/invitations/{gi['id']}", f"/invitations/{ki['id']}", h_g=fbg, h_k=fbk,
     generated=True, also=inv_keys)
twin("invitation card, not on the list", "GET", f"/invitations/{gi['id']}", f"/invitations/{ki['id']}", h_g=fag, h_k=fak)
compare("invitation card unknown", "GET", "/invitations/nope", None, fbk)
twin("rsvp bad answer", "POST", f"/invitations/{gi['id']}/rsvp", f"/invitations/{ki['id']}/rsvp",
     json.dumps({"answer": "maybe"}), json.dumps({"answer": "maybe"}), fbg, fbk)
twin("rsvp bad plus one", "POST", f"/invitations/{gi['id']}/rsvp", f"/invitations/{ki['id']}/rsvp",
     json.dumps({"answer": "yes", "plusOne": 6}), json.dumps({"answer": "yes", "plusOne": 6}), fbg, fbk)
twin("rsvp not on the list", "POST", f"/invitations/{gi['id']}/rsvp", f"/invitations/{ki['id']}/rsvp",
     json.dumps({"answer": "yes"}), json.dumps({"answer": "yes"}), fag, fak)
twin("rsvp", "POST", f"/invitations/{gi['id']}/rsvp", f"/invitations/{ki['id']}/rsvp",
     json.dumps({"answer": "yes", "plusOne": 2}), json.dumps({"answer": "yes", "plusOne": 2}), fbg, fbk)
twin("web card", "GET", f"/i/{gtok}", f"/i/{ktok}", generated=True, also=inv_keys)
compare("web card unknown", "GET", "/i/nope", None)
twin("web rsvp without a name", "POST", f"/i/{gtok}/rsvp", f"/i/{ktok}/rsvp", json.dumps({"answer": "yes"}),
     json.dumps({"answer": "yes"}))
twin("web rsvp bad answer", "POST", f"/i/{gtok}/rsvp", f"/i/{ktok}/rsvp", json.dumps({"answer": "x", "guestName": "Т"}),
     json.dumps({"answer": "x", "guestName": "Т"}))
compare("web rsvp unknown", "POST", "/i/nope/rsvp", json.dumps({"answer": "yes", "guestName": "Т"}))
twin("web rsvp", "POST", f"/i/{gtok}/rsvp", f"/i/{ktok}/rsvp", json.dumps({"answer": "no", "guestName": " Тётя ", "plusOne": 9}),
     json.dumps({"answer": "no", "guestName": " Тётя ", "plusOne": 9}))
twin("rsvp dashboard", "GET", f"/events/{gf}/rsvp", f"/events/{kf}/rsvp", h_g=auth, h_k=auth, generated=True,
     also=inv_keys)
twin("rsvp dashboard for a guest", "GET", f"/events/{gf}/rsvp", f"/events/{kf}/rsvp", h_g=fbg, h_k=fbk)
compare("rsvp dashboard, no invitation", "GET", f"/events/{kp}/rsvp", None, auth)
compare("rsvp dashboard unknown event", "GET", "/events/nope/rsvp", None, auth)

# ---------- game: profile, missions, fog, leaderboards, time capsules (phase 2b) ----------
# Badges, missions, districts and visits have no API (the pulse job and check-ins write them):
# with PARITY_PSQL the script inserts the same rows for the Kotlin twin and the Go twin.
if os.environ.get("PARITY_PSQL"):
    import subprocess
    sql = f"""
    INSERT INTO districts (id, name, geojson) VALUES ('d{run}a', 'Есиль {run}', '{{}}'), ('d{run}b', 'Алматы {run}', '{{}}');
    INSERT INTO badges (id, code, title, emoji) VALUES ('b{run}', 'first{run}', 'Первый выход', '🏅');
    """
    for u in (fak_id, fag_id):
        sql += f"""
        INSERT INTO district_visits (user_id, district_id) VALUES ('{u}', 'd{run}a'), ('{u}', 'd{run}b');
        INSERT INTO user_badges (user_id, badge_id) VALUES ('{u}', 'b{run}');
        INSERT INTO missions (id, user_id, kind, progress, target, reward_xp, multiplier) VALUES
          ('m{run}{u[:8]}1', '{u}', 'friend_event', 1, 3, 50, 2.5), ('m{run}{u[:8]}2', '{u}', 'new_district', 0, 1, 20, 1);
        INSERT INTO missions (id, user_id, kind, target, status) VALUES ('m{run}{u[:8]}3', '{u}', 'old', 1, 'done');
        INSERT INTO xp_events (id, user_id, source, amount) VALUES ('x{run}{u[:8]}', '{u}', 'mission', 340);"""
    for u in (fbk_id, fbg_id):
        sql += f"\n        INSERT INTO xp_events (id, user_id, source, amount) VALUES ('x{run}{u[:8]}', '{u}', 'mission', 1600);"
    sql += f"\n    INSERT INTO district_visits (user_id, district_id) VALUES ('{fbk_id}', 'd{run}b'), ('{fbg_id}', 'd{run}b');"
    subprocess.run(["psql", os.environ["PARITY_PSQL"], "-qc", sql], check=True)
compare("districts leaderboard", "GET", "/districts/leaderboard", None, ranked="visits")
compare("game profile without token", "GET", "/game/profile", None)
twin("game profile", "GET", "/game/profile", "/game/profile", h_g=fag, h_k=fak)
twin("game profile, empty", "GET", "/game/profile", "/game/profile", h_g=bg, h_k=bk)
twin("game missions", "GET", "/game/missions", "/game/missions", h_g=fag, h_k=fak, generated=True)
twin("fog", "GET", "/map/fog", "/map/fog", h_g=fag, h_k=fak)
twin("fog, empty", "GET", "/map/fog", "/map/fog", h_g=bg, h_k=bk)
twin("players, friends", "GET", "/game/leaderboard/users?scope=friends", "/game/leaderboard/users?scope=friends",
     h_g=fag, h_k=fak, generated=True, also=("userId",))
twin("players, friends of a loner", "GET", "/game/leaderboard/users?scope=friends", "/game/leaderboard/users?scope=friends",
     h_g=bg, h_k=bk, generated=True, also=("userId", "name"))  # the twins are named bizkt / bizgo
compare("players, global", "GET", "/game/leaderboard/users", None, me, ranked="xp")
compare("players, unknown scope is global", "GET", "/game/leaderboard/users?scope=city", None, me, ranked="xp")
_, stranger_id = person("capstr", "Чужой")
cap = {"lat": 51.128, "lng": 71.43, "bodyText": "Привет из прошлого"}
compare("capsule empty", "POST", "/capsules", json.dumps({**cap, "bodyText": " ", "recipientType": "public"}), fak)
compare("capsule without a friend", "POST", "/capsules", json.dumps({**cap, "recipientType": "user"}), fak)
compare("capsule for a stranger", "POST", "/capsules", json.dumps({**cap, "recipientType": "user", "recipientId": stranger_id}), fak)
compare("capsule bad recipient", "POST", "/capsules", json.dumps({**cap, "recipientType": "all"}), fak)
compare("ERR capsule missing lat", "POST", "/capsules", json.dumps({"lng": 71.43, "recipientType": "public"}), fak)
compare("capsule create (Kotlin schema mismatch)", "POST", "/capsules", json.dumps({**cap, "recipientType": "public"}), fak,
        generated=True)
compare("capsules nearby (Kotlin schema mismatch)", "GET", "/capsules/nearby?bbox=51,71,52,72", None, fak)
compare("capsule open unknown (Kotlin schema mismatch)", "POST", "/capsules/nope/open", "{}", fak)

# ---------- map pulse (phase 2c) ----------
# Both servers share the parity database and both run the 30-second job, so /map/pulse reads the
# same tables; the rules of the job are covered by the Go unit and PostgreSQL tests.
compare("pulse", "GET", "/map/pulse", None)
compare("pulse in a box", "GET", "/map/pulse?bbox=51,71,52,72", None)
compare("pulse with a broken box", "GET", "/map/pulse?bbox=a,b", None)
compare("ping without token", "POST", "/map/ping", json.dumps({"lat": 51.1, "lng": 71.4}))
compare("ERR ping without lng", "POST", "/map/ping", json.dumps({"lat": 51.1}), me)
spot = 60 + (int(run) % 10000) / 1e6  # a coordinate only this run uses
compare("ping", "POST", "/map/ping", json.dumps({"lat": spot, "lng": 71.4}), me)
if os.environ.get("PARITY_PSQL"):
    import subprocess
    # The same user pinged both servers: the daily hash must be the same, so the two rows are one person.
    out = subprocess.run(["psql", os.environ["PARITY_PSQL"], "-Atc",
                          f"SELECT count(*), count(DISTINCT user_hash), min(length(user_hash)) FROM location_pings WHERE lat = {spot}"],
                         capture_output=True, text=True, check=True).stdout.strip()
    results.append(("same daily ping hash (2 rows, 1 person, 48 hex)", [] if out == "2|1|48" else [f"got {out}"]))

# ---------- push (phase 2c) ----------
# Neither parity server has FCM settings: sending is a no-op on both, so the count is 0.
compare("push register without token", "POST", "/push/register", json.dumps({"token": "t"}))
compare("push register blank", "POST", "/push/register", json.dumps({"token": " "}), me)
compare("ERR push register missing token", "POST", "/push/register", json.dumps({"platform": "ios"}), me)
compare("push register", "POST", "/push/register", json.dumps({"token": f"tok-{run}", "platform": "ios"}), me)
compare("push register default platform", "POST", "/push/register", json.dumps({"token": f"tok2-{run}"}), me)
compare("push test without key", "POST", "/admin/push/test", json.dumps({"userId": "u", "title": "t", "body": "b"}))
compare("push test", "POST", "/admin/push/test", json.dumps({"userId": "u", "title": "t", "body": "b"}), admin)
compare("ERR push test missing body", "POST", "/admin/push/test", json.dumps({"userId": "u", "title": "t"}), admin)

# ---------- media, reels, Mux (phase 2c) ----------
# Neither server has S3_* or Mux settings: uploads go to the database fallback, video is "storage".
# Upload links are signed with the shared ADMIN_KEY, so a link one server signs works on the other.
URLS = ("mediaId", "uploadUrl", "publicUrl", "url", "createdAt")
compare("presign without token", "POST", "/media/presign", json.dumps({"kind": "image", "contentType": "image/png"}))
compare("presign bad kind", "POST", "/media/presign", json.dumps({"kind": "audio", "contentType": "audio/mp3"}), auth)
compare("presign bad type", "POST", "/media/presign", json.dumps({"kind": "image", "contentType": "image/bmp"}), auth)
compare("presign video type for image", "POST", "/media/presign", json.dumps({"kind": "image", "contentType": "video/mp4"}), auth)
compare("ERR presign missing kind", "POST", "/media/presign", json.dumps({"contentType": "image/png"}), auth)
a, b = compare("presign image", "POST", "/media/presign", json.dumps({"kind": "image", "contentType": "image/png"}), auth,
               generated=True, also=URLS)
kp, gp = json.loads(a[2]), json.loads(b[2])
a, b = compare("presign video (storage)", "POST", "/media/presign", json.dumps({"kind": "video", "contentType": "video/mp4",
        "sizeBytes": 1000}), auth, generated=True, also=URLS)
# Reels must point at the author's own uploads (Go): each server gets the links it handed out.
kvurl, gvurl = json.loads(a[2])["publicUrl"], json.loads(b[2])["publicUrl"]


def local(u):
    p = urllib.parse.urlsplit(u)
    return p.path + ("?" + p.query if p.query else "")


png = b"\x89PNG\r\n\x1a\n" + bytes(range(256)) * 8
kup, gup = local(kp["uploadUrl"]), local(gp["uploadUrl"])
ktype = {"Content-Type": "image/png"}
compare("upload bad signature", "PUT", gup.replace("sig=", "sig=0"), png, ktype, kt_path=kup.replace("sig=", "sig=0"))
compare("upload expired", "PUT", gup.split("?")[0] + "?exp=1&sig=00", png, ktype, kt_path=kup.split("?")[0] + "?exp=1&sig=00")
compare("upload html refused", "PUT", gup, b"<html></html>", {"Content-Type": "text/html"}, kt_path=kup)
compare("upload without content type", "PUT", gup, png, {"Content-Type": ""}, kt_path=kup)


def declared(base, path, length):
    """Headers only: a Content-Length over the limit is refused before any byte of the body."""
    import http.client
    u = urllib.parse.urlsplit(base)
    c = http.client.HTTPConnection(u.hostname, u.port, timeout=20)
    c.putrequest("PUT", path)
    c.putheader("Content-Type", "image/png")
    c.putheader("Content-Length", str(length))
    c.endheaders()
    r = c.getresponse()
    out = (r.status, r.read())
    c.close()
    return out


tk, tg = declared(KT, kup, 8 * 1024 * 1024 + 1), declared(GO, gup, 8 * 1024 * 1024 + 1)
results.append(("upload declared too large", [] if tk[0] == tg[0] == 413 and json.loads(tk[1]) == json.loads(tg[1])
                else [f"kt {tk}, go {tg}"]))
compare("upload", "PUT", gup, png, ktype, kt_path=kup)
# A link signed by one server is accepted by the other (same secret, same formula).
st, _, _ = call(GO, "PUT", kup, png, ktype)
st2, _, _ = call(KT, "PUT", gup, png, ktype)
results.append(("upload links work across servers", [] if (st, st2) == (200, 200) else [f"go {st}, kt {st2}"]))
kfile, gfile = local(kp["publicUrl"]), local(gp["publicUrl"])
compare("file", "GET", gfile, None, kt_path=kfile)
compare("file range", "GET", gfile, None, {"Range": "bytes=10-19"}, kt_path=kfile)
compare("file open range", "GET", gfile, None, {"Range": "bytes=2000-"}, kt_path=kfile)
compare("file suffix range", "GET", gfile, None, {"Range": "bytes=-5"}, kt_path=kfile)
compare("file bad range is whole", "GET", gfile, None, {"Range": "bytes=9999-"}, kt_path=kfile)
compare("file missing", "GET", "/media/files/image/x/nope.png", None)

conf = lambda m, ev: json.dumps({"mediaId": m["mediaId"], "url": m["publicUrl"], "contentType": "image/png", "kind": "image",
                                 "eventId": ev})
compare("confirm without token", "POST", "/media/confirm", conf(gp, go_event))
compare("ERR confirm missing url", "POST", "/media/confirm", json.dumps({"mediaId": "m", "contentType": "image/png",
        "kind": "image"}), auth)
compare("confirm", "POST", "/media/confirm", conf(gp, go_event), auth, kt_body=conf(kp, kt_event), generated=True,
        also=URLS + ("eventId",))
compare("confirm again (Kotlin primary-key 500)", "POST", "/media/confirm", conf(gp, go_event), auth,
        kt_body=conf(kp, kt_event))
compare("event media", "GET", f"/events/{go_event}/media", None, auth, kt_path=f"/events/{kt_event}/media",
        generated=True, also=URLS + ("eventId",))
compare("event media as guest", "GET", f"/events/{go_event}/media", None, kt_path=f"/events/{kt_event}/media",
        generated=True, also=URLS + ("eventId",))
compare("event media unknown event", "GET", "/events/nope/media", None, auth)
compare("media by id", "GET", f"/media/{gp['mediaId']}", None, auth, kt_path=f"/media/{kp['mediaId']}",
        generated=True, also=URLS + ("eventId",))
compare("media unknown", "GET", "/media/nope", None, auth)
a, b = compare("presign loose image", "POST", "/media/presign", json.dumps({"kind": "image", "contentType": "image/jpeg"}),
               auth, generated=True, also=URLS)
kl, gl = json.loads(a[2]), json.loads(b[2])
loose = lambda m: json.dumps({"mediaId": m["mediaId"], "url": m["publicUrl"], "contentType": "image/jpeg", "kind": "image"})
compare("confirm without event", "POST", "/media/confirm", loose(gl), auth, kt_body=loose(kl), generated=True, also=URLS)
compare("loose media by owner", "GET", f"/media/{gl['mediaId']}", None, auth, kt_path=f"/media/{kl['mediaId']}",
        generated=True, also=URLS)
compare("loose media by someone else", "GET", f"/media/{gl['mediaId']}", None, me, kt_path=f"/media/{kl['mediaId']}")
compare("loose media as guest", "GET", f"/media/{gl['mediaId']}", None, kt_path=f"/media/{kl['mediaId']}")
mux_conf = {"mediaId": "mux-nope", "url": "", "contentType": "video/mp4", "kind": "video"}
compare("mux confirm without event", "POST", "/media/confirm", json.dumps(mux_conf), auth)
compare("mux confirm as image", "POST", "/media/confirm", json.dumps({**mux_conf, "kind": "image"}), auth)
compare("mux confirm unknown upload", "POST", "/media/confirm", json.dumps({**mux_conf, "eventId": go_event}), auth,
        kt_body=json.dumps({**mux_conf, "eventId": kt_event}))
compare("mux confirm unknown event", "POST", "/media/confirm", json.dumps({**mux_conf, "eventId": "nope"}), auth)

compare("video without token", "POST", "/videos", json.dumps({"mediaUrl": "https://x/v.mp4"}))
compare("video without url", "POST", "/videos", json.dumps({"caption": "Привет"}), auth)
own = lambda url, **kw: json.dumps({"mediaUrl": url, **kw})
compare("video unknown event", "POST", "/videos", own(gvurl, eventId="nope"), auth, kt_body=own(kvurl, eventId="nope"))
compare("video foreign link (Kotlin stores any URL)", "POST", "/videos", own("https://cdn.example/v.mp4"), auth, generated=True)
compare("video someone else's upload (Kotlin stores any URL)", "POST", "/videos", own(gvurl), me, kt_body=own(kvurl), generated=True)
compare("confirm foreign link (Kotlin stores any URL)", "POST", "/media/confirm", json.dumps({"mediaId": f"f{run}", "url":
        "https://cdn.example/a.png", "contentType": "image/png", "kind": "image"}), auth, generated=True)
VURLS = ("mediaUrl", "thumb", "eventId")
a, b = compare("video", "POST", "/videos", own(gvurl, eventId=go_event, caption="  Танцы  "), auth,
               kt_body=own(kvurl, eventId=kt_event, caption="  Танцы  "), generated=True, also=VURLS)
kv, gv = json.loads(a[2]).get("id", "?"), json.loads(b[2]).get("id", "?")
compare("video without event, own category", "POST", "/videos", own(gvurl, thumb=gp["publicUrl"], category="sport"), auth,
        kt_body=own(kvurl, thumb=kp["publicUrl"], category="sport"), generated=True, also=VURLS)
compare("video blank event", "POST", "/videos", own(gvurl, eventId="  "), auth, kt_body=own(kvurl, eventId="  "),
        generated=True, also=VURLS)
compare("mux video without event", "POST", "/videos", json.dumps({"mediaId": "mux-nope"}), auth)
compare("mux video unknown upload", "POST", "/videos", json.dumps({"mediaId": "mux-nope", "eventId": go_event}), auth,
        kt_body=json.dumps({"mediaId": "mux-nope", "eventId": kt_event}))
compare("mux video long caption", "POST", "/videos", json.dumps({"mediaId": "mux-n", "eventId": go_event, "caption": "я" * 501}),
        auth, kt_body=json.dumps({"mediaId": "mux-n", "eventId": kt_event, "caption": "я" * 501}))
compare("react without token", "POST", f"/videos/{gv}/react", "{}")
compare("react unknown", "POST", "/videos/nope/react", "{}", auth)
compare("react", "POST", f"/videos/{gv}/react", "{}", auth, kt_path=f"/videos/{kv}/react")
compare("react again", "POST", f"/videos/{gv}/react", "{}", auth, kt_path=f"/videos/{kv}/react")
compare("react by another", "POST", f"/videos/{gv}/react", "{}", me, kt_path=f"/videos/{kv}/react")
created = {}
if os.environ.get("PARITY_PSQL"):
    import subprocess
    for line in subprocess.run(["psql", os.environ["PARITY_PSQL"], "-Atc", "SELECT id, created_at_ms FROM videos"],
                               capture_output=True, text=True, check=True).stdout.split():
        vid_id, ms = line.split("|")
        created[vid_id] = int(ms)
a, b = compare("videos now", "GET", "/videos/now", None, newest=lambda i: created.get(i, 0))
go_feed = [v["id"] for v in json.loads(b[2])]
results.append(("videos now: Go keeps newest first, ties by id",
                [] if go_feed == [v for v in sorted(go_feed, key=lambda i: (-created.get(i, 0), i))] else ["order"]))
compare("videos now with likes", "GET", "/videos/now", None, me, newest=lambda i: created.get(i, 0))
compare("mux webhook off", "POST", "/webhooks/mux", json.dumps({"type": "video.asset.ready", "id": "e", "data": {}}),
        {"mux-signature": "t=1,v1=00"})

# ---------- report ----------
# Deliberate, documented deviations: Kotlin answers a body it cannot parse, or one without a
# required field, with 500 INTERNAL (an uncaught exception); Go answers 400 BAD_REQUEST.
# PATCH /users/me with nothing to change crashes Kotlin (Exposed builds an UPDATE without SET):
# 500; Go answers the unchanged profile.
# A comment or a bell on an event that does not exist breaks a foreign key: Kotlin 500, Go 404.
# A friend request or an invitation for an account that does not exist: Kotlin 500, Go 422 USER_NOT_FOUND.
# Time capsules: Kotlin maps opens_at_ms/opened_at_ms, the Flyway schema has opens_at/opened_at, so
# every Kotlin request that reaches the table is a 500; Go uses the schema's columns.
EXPECTED = {"ERR create bad json", "ERR login missing password", "PATCH /users/me blank name", "PATCH /users/me empty",
            "comment on unknown event", "bell on unknown event",
            "ERR business apply missing fields", "ERR quest missing points",
            "friend request unknown user", "ERR friend request missing user", "ERR share location without lng",
            "ERR invitation missing event", "invitation unknown guest", "ERR capsule missing lat",
            "capsule create (Kotlin schema mismatch)", "capsules nearby (Kotlin schema mismatch)",
            "capsule open unknown (Kotlin schema mismatch)", "ERR ping without lng",
            "ERR push register missing token", "ERR push test missing body",
            "ERR presign missing kind", "ERR confirm missing url", "confirm again (Kotlin primary-key 500)",
            "video foreign link (Kotlin stores any URL)", "video someone else's upload (Kotlin stores any URL)",
            "confirm foreign link (Kotlin stores any URL)"}
bad = [(n, d) for n, d in results if d and n not in EXPECTED]
for name, diffs in results:
    print(("EXPECTED " if diffs and name in EXPECTED else "DIFF " if diffs else "same ") + name)
    for d in diffs:
        print("    " + d)
print(f"\n{len(results) - len(bad)} of {len(results)} requests answered the same "
      f"(expected deviations: {len([n for n, d in results if d and n in EXPECTED])}; "
      f"same JSON with Kotlin's pretty-print whitespace: {len(formats)})")
sys.exit(1 if bad else 0)
