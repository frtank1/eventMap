#!/usr/bin/env python3
"""Side-by-side check: the Kotlin and Go servers answer the same requests the same way.

Both servers must run against ONE database (Kotlin migrates it with Flyway, Go only checks
the version), with the same ADMIN_KEY and JWT_SECRET. Local or staging only, never production:
the script writes test events, suggestions, reports and a venue plan.

  KT=http://127.0.0.1:18082 GO=http://127.0.0.1:18083 ADMIN_KEY=... python3 scripts/parity.py

Compared: status, Content-Type and the headers clients rely on, and the body byte for byte
(after replacing generated ids and timestamps where the two servers create different rows).
"""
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
    return {"X-Forwarded-For": f"10.0.0.1, 203.0.{_seq[0] // 250}.{_seq[0] % 250 + 1}"}


def mask(v, keys):
    if isinstance(v, dict):
        return {k: ("<masked>" if k in keys else mask(x, keys)) for k, x in v.items()}
    if isinstance(v, list):
        return [mask(x, keys) for x in v]
    return v


formats = []


def ties(v):
    return isinstance(v, list) and all(isinstance(e, dict) and "startAt" in e and "id" in e for e in v) and \
        [e["startAt"] for e in v] == sorted(e["startAt"] for e in v)


def compare(name, method, path, body=None, headers=None, generated=False, kt_path=None, kt_body=None, also=(),
            guest=False):
    """generated=True: each server acts on its own row; ids, timestamps and `also` keys are masked."""
    ha = {**(headers or {}), **(client() if guest else {})}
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
            if ties(ja) and ties(jb):
                # Events with the same startAt have no defined order on either server (ORDER BY
                # start_at only): compare them within a tie by id. Repeated runs in one hour create ties.
                ja, jb = sorted(ja, key=lambda e: (e["startAt"], e["id"])), sorted(jb, key=lambda e: (e["startAt"], e["id"]))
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
        compare("GET " + name, "GET", path, None, h)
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
compare("reads after the writes", "GET", "/events", None, None)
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

# ---------- report ----------
# Deliberate, documented deviations: Kotlin answers a body it cannot parse, or one without a
# required field, with 500 INTERNAL (an uncaught exception); Go answers 400 BAD_REQUEST.
# PATCH /users/me with nothing to change crashes Kotlin (Exposed builds an UPDATE without SET):
# 500; Go answers the unchanged profile.
EXPECTED = {"ERR create bad json", "ERR login missing password", "PATCH /users/me blank name", "PATCH /users/me empty"}
bad = [(n, d) for n, d in results if d and n not in EXPECTED]
for name, diffs in results:
    print(("EXPECTED " if diffs and name in EXPECTED else "DIFF " if diffs else "same ") + name)
    for d in diffs:
        print("    " + d)
print(f"\n{len(results) - len(bad)} of {len(results)} requests answered the same "
      f"(expected deviations: {len([n for n, d in results if d and n in EXPECTED])}; "
      f"same JSON with Kotlin's pretty-print whitespace: {len(formats)})")
sys.exit(1 if bad else 0)
