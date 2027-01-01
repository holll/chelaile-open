import json
import os
import socket
import subprocess
import sys
import tempfile
import threading
import time
import urllib.parse
import urllib.request
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from playwright.sync_api import sync_playwright, expect

CITY = {"cityId": "qa-city", "cityName": "合成城", "pinyin": "hecheng"}
OTHER = {"cityId": "other-city", "cityName": "另一座城", "pinyin": "lingyi"}
LINE = {"lineId": "qa-line", "name": "38", "lineNo": "38", "startSn": "起点", "endSn": "终点", "direction": 1}
REV = {**LINE, "direction": 0, "startSn": "终点", "endSn": "起点"}
STATION = {"sId": "logical-stop", "physicalStId": "physical-stop", "sn": "测试公交站", "distance": 25}
STOPS = [{"sId": "stop-1", "sn": "起点", "order": 1}, {"sId": "stop-2", "sn": "终点", "order": 2}]
NEAR = {"line": LINE, "targetStation": {**STATION, "distanceToSp": 25}, "stnStates": []}
LEGACY_FAVORITE = {"lineId": "demo-legacy-line", "lineName": "历史演示线路", "startSn": "样例起点", "endSn": "样例终点", "cityId": CITY["cityId"]}
NORMAL_FAVORITE = {"lineId": LINE["lineId"], "lineName": "保留的关注线路", "startSn": "保留起点", "endSn": "保留终点", "cityId": CITY["cityId"], "direction": 0}
STALE_SHELL = "chelaile-shell-legacy-demo"
FORMER_FIXTURE = "/app/transit/fixtures.js"
ADMIN = "testadmin"
ADMIN_PASSWORD = "synthetic-admin-passphrase"
MEMBER = "testmember"
MEMBER_PASSWORD = "synthetic-member-passphrase"
requests = []


def launch_gateway(binary, addr, source_port, auth_dir):
    env = {
        **os.environ,
        "CHELAILE_LISTEN": addr,
        "CHELAILE_AUTH_DB": os.path.join(auth_dir, "accounts.db"),
        "CHELAILE_PUBLIC_ORIGIN": "",
        "CHELAILE_DATA_MODE": "authorized",
        "CHELAILE_DATA_URL": f"http://127.0.0.1:{source_port}",
        "CHELAILE_WEB_DIR": "",
        "CHELAILE_DATA_TOKEN": "",
        "CHELAILE_PUSH_URL": "",
        "CHELAILE_BASE_URL": "",
        "CHELAILE_API_BASE_URL": "",
    }
    subprocess.run([binary, "admin-create", ADMIN], input=ADMIN_PASSWORD + "\n", text=True,
                   env=env, check=True, timeout=15, stdout=subprocess.DEVNULL)
    return subprocess.Popen([binary], env=env, stdout=subprocess.DEVNULL)


def fill_credentials(form, username, password):
    expect(form).to_be_visible()
    form.locator("#account-username").fill(username)
    form.locator("#account-password").fill(password)


def login(page, username, password):
    form = page.locator("#account-login-form")
    fill_credentials(form, username, password)
    form.get_by_role("button", name="登录", exact=True).click()
    expect(page.locator("nav.tabbar")).to_be_visible()


def session(page, base, username, admin):
    resp = page.request.get(base + "/api/account/session")
    assert resp.ok, resp.status
    user = resp.json()["data"]
    assert user["id"] and user["username"] == username and user["admin"] is admin, user
    return user


def account_key(key, account_id):
    return f"{key}.account.{account_id}"


def seed_old_shell(ctx, base):
    # Seed the previous worker's cache before booting the app and its replacement worker.
    seed = ctx.new_page()
    seed.route(base + "/legacy-bootstrap", lambda route: route.fulfill(content_type="text/html", body="<!doctype html><title>Legacy state seed</title>"))
    seed.goto(base + "/legacy-bootstrap")
    seed.evaluate('''async ({shell, fixture}) => {
        const cache = await caches.open(shell);
        await cache.put(fixture, new Response("legacy demo fixture"));
    }''', {"shell": STALE_SHELL, "fixture": FORMER_FIXTURE})
    seed.close()


def seed_legacy_state(page, account_id):
    now = int(time.time() * 1000)
    favorite = {**NORMAL_FAVORITE, "addedAt": now}
    reminder = {
        "id": "keep-reminder", "lineId": LINE["lineId"], "lineName": LINE["name"],
        "cityId": CITY["cityId"], "direction": 0, "stationName": "保留的提醒站点",
        "nextStationName": "", "stationOrder": 1, "advance": 0, "kind": "board",
        "createdAt": now - 120_000, "expiresAt": now - 60_000, "mode": "local", "status": "expired",
    }
    old_reminder = {**reminder, "id": "legacy-reminder", "lineId": LEGACY_FAVORITE["lineId"], "stationName": "历史演示提醒"}
    scoped = {
        "chelaile.city": CITY,
        "chelaile.localReminders": [old_reminder, reminder],
        "chelaile.favs": [{**LEGACY_FAVORITE, "addedAt": now}, favorite],
        "chelaile.lastPage": {"kind": "line", **LEGACY_FAVORITE},
    }
    storage = {
        **{account_key(key, account_id): value for key, value in scoped.items()},
        "chelaile.geo": "legacy coordinates", "chelaile.geoMeta": "legacy time",
        "chelaile.demo": True, "chelaile.demoReminders": [old_reminder],
    }
    page.evaluate('''storage => {
        for (const [key, value] of Object.entries(storage)) localStorage.setItem(key, JSON.stringify(value));
    }''', storage)
    return favorite, reminder


def stored(page, key, account_id):
    return page.evaluate("key => JSON.parse(localStorage.getItem(key))", account_key(key, account_id))


class Source(BaseHTTPRequestHandler):
    def log_message(self, *_): pass
    def do_GET(self):
        url = urllib.parse.urlparse(self.path)
        q = urllib.parse.parse_qs(url.query)
        requests.append((url.path, q))
        data = {
            "/api/cities": [CITY, OTHER],
            "/api/locate": {"name": CITY["cityName"], "city": CITY} if q.get("lat") != ["12"] else {"name": None, "city": None},
            "/api/nearby/lines": {"nearLines": [{"lines": [NEAR, {**NEAR, "line": REV}], "distance": 25}]},
            "/api/nearby/stations": {"nearStations": [STATION, {"sId": "unknown", "sn": "测试公交站对面"}]},
            "/api/station/physical-stop": {"stationList": [{"sn": STATION["sn"], "physicalStId": "physical-stop", "lines": [NEAR]}]},
            "/api/lines": [{"lineId": "qa-line", "lineName": "38", "startStopName": "起点", "endStopName": "终点", "direction": 1}],
            "/api/line/qa-line/route": {"line": LINE, "stations": STOPS, "route": []},
            "/api/line/qa-line/detail": {"line": LINE, "stations": STOPS, "buses": [], "realData": False},
        }.get(url.path)
        status = 404 if data is None else 200
        body = json.dumps({"ok": status == 200, "data": data}).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(body)

source = ThreadingHTTPServer(("127.0.0.1", 0), Source)
threading.Thread(target=source.serve_forever, daemon=True).start()
with socket.socket() as sock:
    sock.bind(("127.0.0.1", 0))
    addr = "127.0.0.1:" + str(sock.getsockname()[1])
base = "http://" + addr
with tempfile.TemporaryDirectory(prefix="chelaile-browser-") as auth_dir, launch_gateway(sys.argv[1], addr, source.server_port, auth_dir) as app:
    try:
        for _ in range(50):
            try:
                with urllib.request.urlopen(base, timeout=1) as resp:
                    assert resp.headers["Permissions-Policy"] == "geolocation=(self)"
                break
            except OSError:
                time.sleep(.06)
        else: raise RuntimeError("Go gateway did not start")
        with sync_playwright() as pw:
            browser = pw.chromium.launch(executable_path=os.environ.get("CHROMIUM_PATH"))
            ctx = browser.new_context(viewport={"width":375,"height":760}, permissions=["geolocation"], geolocation={"latitude": 34.123456, "longitude": 107.654321})
            seed_old_shell(ctx, base)
            page = ctx.new_page()
            errors = []
            browser_paths = []
            page.on("pageerror", lambda err: errors.append(str(err)))
            page.on("request", lambda req: browser_paths.append(urllib.parse.unquote(urllib.parse.urlparse(req.url).path)))
            page.goto(base)
            expect(page.get_by_role("heading", name="登录", exact=True)).to_be_visible()
            expect(page.locator("#account-login-form")).to_be_visible()
            expect(page.locator("#account-register-form, nav.tabbar, .location-card")).to_have_count(0)
            assert {path for path in browser_paths if path.startswith("/api/")} == {"/api/account/session"}
            for path in ("/api/account/session", "/api/health", "/api/cities", "/api/locate?lat=12&lng=38",
                         "/api/nearby/lines", "/api/line/qa-line/detail", "/api/station/physical-stop",
                         "/api/push/vapid-public-key", "/api/reminders"):
                assert page.request.get(base + path).status == 401, path
            assert page.request.post(base + "/api/reminders", data={}, headers={"Origin": base}).status == 401
            assert not requests, requests

            login(page, ADMIN, ADMIN_PASSWORD)
            admin_id = session(page, base, ADMIN, True)["id"]
            favorite, reminder = seed_legacy_state(page, admin_id)
            page.goto(base + "/?legacy-state")
            expect(page).to_have_url(base + "/?legacy-state#/near")
            expect(page.get_by_role("button", name="使用浏览器定位")).to_be_visible(timeout=3000)
            expect(page.locator(".location-card .location-label")).to_contain_text("合成城")
            expect(page.locator(".stop-group")).to_have_count(0)
            assert not any(path in {"/api/locate", "/api/nearby/lines", "/api/nearby/stations"} for path, _ in requests)
            for key in ("chelaile.geo", "chelaile.geoMeta", "chelaile.demo", "chelaile.demoReminders"):
                page.wait_for_function("key => localStorage.getItem(key) === null", arg=key)
            page.wait_for_function("key => JSON.parse(localStorage.getItem(key))?.length === 1",
                                   arg=account_key("chelaile.localReminders", admin_id))
            assert stored(page, "chelaile.localReminders", admin_id) == [reminder]
            assert stored(page, "chelaile.favs", admin_id) == [favorite]
            assert stored(page, "chelaile.city", admin_id) == CITY
            assert stored(page, "chelaile.lastPage", admin_id)["kind"] == "near"

            # A pasted bookmark (including an encoded prefix) and hash changes in
            # an already loaded app both replace the invalid route with Nearby.
            page.goto(base + "/?legacy-bookmark#/line/demo%2Dlegacy-line?name=old")
            expect(page).to_have_url(base + "/?legacy-bookmark#/near")
            page.goto(base + "/?legacy-station#/station/demo-legacy-station?name=old")
            expect(page).to_have_url(base + "/?legacy-station#/near")
            page.evaluate('location.hash = "#/station/demo-legacy-station"')
            expect(page).to_have_url(base + "/?legacy-station#/near")
            assert not any(path.startswith(("/api/line/demo-", "/api/station/demo-")) for path in browser_paths)

            page.get_by_role("button", name="关注", exact=True).click()
            expect(page.get_by_role("button", name=NORMAL_FAVORITE["lineName"], exact=True)).to_be_visible()
            expect(page.get_by_text(LEGACY_FAVORITE["lineName"], exact=True)).to_have_count(0)
            page.get_by_role("button", name="设置", exact=True).click()
            expect(page.get_by_text(reminder["stationName"], exact=False)).to_be_visible()
            expect(page.get_by_text("历史演示提醒", exact=False)).to_have_count(0)
            expect(page.get_by_role("button", name="演示模式")).to_have_count(0)
            page.get_by_role("button", name="附近", exact=True).click()
            page.get_by_role("button", name="使用浏览器定位").click()
            expect(page.get_by_text("已定位到 合成城。")).to_be_visible()
            expect(page.get_by_text("起点 → 终点")).to_be_visible()
            assert any(path == "/api/locate" and q.get("lat") == ["34.123456"] for path, q in requests)
            assert not page.evaluate('JSON.stringify(localStorage).includes("34.123456")')
            page.get_by_label("附近线路方向").select_option("merged")
            expect(page.get_by_text("双方向", exact=True)).to_be_visible()
            page.get_by_role("button", name="搜索", exact=True).click()
            page.get_by_role("button", name="附近公交站", exact=True).click()
            page.get_by_label("附近站点名称").fill("测试公交")
            expect(page.get_by_role("button", name="站 测试公交站对面 暂无站台详情")).to_be_disabled()
            page.get_by_role("button", name="站 测试公交站 查看本站线路", exact=False).click()
            expect(page.get_by_role("heading", name="站点详情")).to_be_visible()
            expect(page.get_by_text("起点 → 终点")).to_be_visible()
            page.get_by_text("起点 → 终点").click()
            expect(page.get_by_role("heading", name="38")).to_be_visible()
            assert "dir=1" in page.url
            expect(page.get_by_role("button", name="收藏")).to_be_visible()
            page.get_by_role("button", name="收藏").click()
            page.get_by_role("button", name="到站提醒", exact=True).click()
            expect(page.get_by_role("dialog", name="到站提醒")).to_be_visible()
            page.locator(".reminder-option").first.click()
            expect(page.get_by_text("后台推送未开启，已设置前台提醒")).to_be_visible()
            page.get_by_role("button", name="关闭", exact=True).first.click()
            page.get_by_role("button", name="设置", exact=True).click()
            page.get_by_label("页面自动刷新").select_option("0")
            page.reload()
            expect(page.get_by_label("页面自动刷新")).to_have_value("0")
            expect(page.get_by_label("纬度")).to_have_value("")
            assert any(path == "/api/line/qa-line/detail" and q.get("direction") == ["1"] and "lat" not in q for path, q in requests)

            page.get_by_role("button", name="手动选城", exact=True).click()
            expect(page.get_by_role("dialog", name="选择城市")).to_be_visible()
            page.keyboard.press("Escape")
            expect(page.get_by_role("dialog", name="选择城市")).to_be_hidden()
            page.get_by_role("button", name="手动选城", exact=True).click()
            page.get_by_label("城市名或拼音").fill("另一座城")
            page.get_by_role("button", name="另一座城", exact=True).click()
            expect(page.locator(".location-card .location-label")).to_contain_text("另一座城")

            # A valid browser fix can still fall outside the source's supported cities.
            before_nearby = sum(path == "/api/nearby/lines" for path, _ in requests)
            ctx.set_geolocation({"latitude": 12, "longitude": 38})
            page.get_by_role("button", name="使用浏览器定位").click()
            expect(page.get_by_text("已获取位置，但未能识别公交城市", exact=False)).to_be_visible()
            assert sum(path == "/api/nearby/lines" for path, _ in requests) == before_nearby
            page.get_by_role("button", name="手动选城").click()
            page.get_by_role("button", name="另一座城 当前城市").click()
            page.get_by_role("button", name="附近", exact=True).click()
            expect(page.get_by_text("起点 → 终点")).to_be_visible()
            assert any(path == "/api/nearby/lines" and q.get("cityId") == ["other-city"] and q.get("lat") == ["12"] for path, q in requests)
            page.get_by_role("button", name="设置", exact=True).click()

            no = browser.new_context()
            no.add_init_script('navigator.geolocation.getCurrentPosition = (_, deny) => deny({code: 1});')
            denied = no.new_page()
            denied.goto(base)
            login(denied, ADMIN, ADMIN_PASSWORD)
            denied.get_by_role("button", name="使用浏览器定位").click()
            expect(denied.get_by_text("定位权限未开启", exact=False)).to_be_visible()
            denied.get_by_role("button", name="手动选城").click()
            expect(denied.get_by_role("dialog", name="选择城市")).to_be_visible()
            no.close()

            page.evaluate('navigator.serviceWorker.ready')
            page.wait_for_function('!!navigator.serviceWorker.controller')
            shell = page.evaluate('caches.keys()')
            assert any(name.startswith("chelaile-shell-") for name in shell), shell
            assert STALE_SHELL not in shell, shell
            assert page.evaluate('caches.match("/app/main.js").then(Boolean)')
            assert not page.evaluate('caches.match("/api/cities").then(Boolean)')
            assert not page.evaluate('path => caches.match(path).then(Boolean)', FORMER_FIXTURE)
            assert page.request.get(base + FORMER_FIXTURE).status == 404

            # The worker can load the gate offline, but a new document cannot
            # verify the session or display any of the previous transit data.
            page.get_by_role("button", name="附近", exact=True).click()
            ctx.set_offline(True)
            page.reload()
            expect(page.get_by_role("heading", name="暂时无法确认登录状态", exact=True)).to_be_visible()
            expect(page.get_by_role("button", name="重试", exact=True)).to_be_visible()
            expect(page.locator("nav.tabbar, .location-card, .stop-group")).to_have_count(0)
            expect(page.get_by_text("起点 → 终点", exact=True)).to_have_count(0)
            expect(page.get_by_text("演示数据（非实时）", exact=False)).to_have_count(0)
            expect(page.get_by_text("碧桂园（凤凰城） → 碧桂园（太阳城）", exact=True)).to_have_count(0)
            ctx.set_offline(False)
            page.reload()
            page.get_by_role("button", name="设置", exact=True).click()

            with page.expect_response(base + "/api/account/invites") as issued:
                page.locator("#account-create-invite").click()
            assert issued.value.ok, issued.value.status
            invite_field = page.locator("#account-invite-url")
            expect(invite_field).to_be_visible()
            invite_url = invite_field.input_value()
            assert invite_url.startswith(base + "/#/register?invite=")

            member_ctx = browser.new_context()
            member = member_ctx.new_page()
            member.on("pageerror", lambda err: errors.append(str(err)))
            member.goto(invite_url)
            form = member.locator("#account-register-form")
            fill_credentials(form, MEMBER, MEMBER_PASSWORD)
            with member.expect_response(base + "/api/account/register") as created:
                form.get_by_role("button", name="创建账号", exact=True).click()
            assert created.value.ok, created.value.status
            expect(member).to_have_url(base + "/#/near")
            member_id = session(member, base, MEMBER, False)["id"]
            assert member_id != admin_id
            member.get_by_role("button", name="设置", exact=True).click()
            expect(member.locator(".account-settings")).to_contain_text(MEMBER)
            expect(member.locator("#account-invites-title, #account-create-invite")).to_have_count(0)
            forbidden = member.request.post(base + "/api/account/invites", data={},
                                            headers={"Origin": base, "X-Chelaile-Account": str(member_id)})
            assert forbidden.status == 403, forbidden.status
            member_ctx.close()

            used_ctx = browser.new_context()
            used = used_ctx.new_page()
            used.on("pageerror", lambda err: errors.append(str(err)))
            used.goto(invite_url)
            form = used.locator("#account-register-form")
            fill_credentials(form, "testreplay", MEMBER_PASSWORD)
            with used.expect_response(base + "/api/account/register") as replayed:
                form.get_by_role("button", name="创建账号", exact=True).click()
            assert replayed.value.status == 410, replayed.value.status
            expect(form.locator("#account-form-error")).to_contain_text("已被使用")
            assert used.request.get(base + "/api/account/session").status == 401
            used_ctx.close()

            # Switch accounts in the original context: a fresh context would
            # have empty localStorage even without per-account isolation.
            admin_favorites = stored(page, "chelaile.favs", admin_id)
            assert favorite in admin_favorites
            page.locator("#account-logout").click()
            expect(page.locator("#account-login-form")).to_be_visible()
            expect(page.locator("nav.tabbar")).to_have_count(0)
            assert page.request.get(base + "/api/account/session").status == 401
            assert page.request.get(base + "/api/cities").status == 401
            login(page, MEMBER, MEMBER_PASSWORD)
            page.get_by_role("button", name="关注", exact=True).click()
            expect(page.locator(".empty")).to_contain_text("还没有关注的线路")
            assert stored(page, "chelaile.favs", admin_id) == admin_favorites
            page.get_by_role("button", name="设置", exact=True).click()
            expect(page.get_by_text(reminder["stationName"], exact=False)).to_have_count(0)
            page.locator("#account-logout").click()
            login(page, ADMIN, ADMIN_PASSWORD)
            page.get_by_role("button", name="关注", exact=True).click()
            expect(page.get_by_role("button", name=NORMAL_FAVORITE["lineName"], exact=True)).to_be_visible()
            assert not errors, errors
            ctx.close()
            browser.close()
        print("Chromium: mandatory login, admin invite registration/replay, logout/account isolation, legacy cleanup, transit smoke and offline auth gate OK")
    finally:
        app.terminate()
        app.wait(timeout=6)
        source.shutdown()
