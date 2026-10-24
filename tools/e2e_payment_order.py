"""Local-only regression: lost order responses, reload recovery, and paid active rides.

Run against a disposable DEV_MODE server: python tools/e2e_payment_order.py [output_dir].
Requires Playwright and Chrome. Never point this at a live deployment.
"""
import json
import os
from pathlib import Path
import secrets
import struct
import sys
import zlib
from urllib.parse import urlparse

from playwright.sync_api import sync_playwright, expect

BASE = os.environ.get("NEIGHBOR_TEST_URL", "http://localhost:8089")
assert urlparse(BASE).hostname in ("localhost", "127.0.0.1"), "Only a disposable local server is allowed"
OUT = Path(sys.argv[1]) if len(sys.argv) > 1 else None
if OUT:
    OUT.mkdir(parents=True, exist_ok=True)
HEADERS = {"X-Requested-With": "neighbor", "Origin": BASE}


def api(ctx, method, path, body=None):
    response = ctx.request.fetch(BASE + "/v1" + path, method=method, data=body, headers=HEADERS)
    assert response.ok, (method, path, response.status, response.text())
    return response.json()


def login(ctx, name):
    phone = "+9198" + str(secrets.randbelow(100_000_000)).zfill(8)
    code = api(ctx, "POST", "/auth/otp", {"phone": phone})["devCode"]
    step = api(ctx, "POST", "/auth/verify", {"phone": phone, "code": code})
    api(ctx, "POST", "/auth/pin", {"ticket": step["ticket"], "pin": "4826"})
    return api(ctx, "PATCH", "/me", {"nick": name, "area": "Test area", "lat": 28.4231, "lng": 77.3381})["id"]


def png():
    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind + data))
    return b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", 8, 8, 8, 2, 0, 0, 0)) + chunk(b"IDAT", zlib.compress((b"\0" + b"\xc8\x50\x28" * 8) * 8)) + chunk(b"IEND", b"")


def screenshot(page, name):
    assert page.evaluate("document.documentElement.scrollWidth <= innerWidth"), "Horizontal page overflow"
    if OUT:
        page.screenshot(path=str(OUT / (name + ".png")), full_page=False, animations="disabled", timeout=60000)


with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.environ.get("NEIGHBOR_CHROME") or None, headless=True, args=["--disable-gpu"])
    buyer = browser.new_context(viewport={"width": 360, "height": 800}, color_scheme="dark")
    seller = browser.new_context(viewport={"width": 360, "height": 800}, color_scheme="dark")
    buyer_id, seller_id = login(buyer, "Buyer test"), login(seller, "Cook test")
    uploaded = seller.request.post(BASE + "/v1/uploads", data=png(), headers={**HEADERS, "Content-Type": "image/png"})
    assert uploaded.ok, uploaded.text()
    dish = api(seller, "POST", "/posts", {"kind": "dish", "title": "Last test plate", "items": [{"name": "Rajma", "price": 80, "qty": 1}], "photos": [uploaded.json()["id"]], "cookedAgo": 0, "avail": "2 hours", "veg": "veg", "pickup": True, "delivery": False})["id"]
    page = buyer.new_page()
    errors = []
    page.on("pageerror", lambda err: errors.append(str(err)))
    page.goto(BASE)
    page.locator('nav [data-go="food"]').click()
    page.locator('[data-act="food-tab"][data-t="ready"]').click()
    page.locator(f'[data-act="dish"][data-pid="{dish}"]').click()
    page.locator('[data-step="1"][data-i="0"]').click()
    bodies, server_replies = [], []

    def lose_response(route):
        bodies.append(route.request.post_data_json)
        response = route.fetch()
        assert response.ok, response.text()
        server_replies.append(response.json())
        route.abort("failed")  # The commit happened, but the buyer never receives its reply.

    pattern = "**/v1/posts/" + dish + "/order"
    page.route(pattern, lose_response)
    page.locator("#oBtn").click()
    expect(page.locator("#retryOrderBtn")).to_be_enabled(timeout=15000)
    assert len(bodies) == 2 and bodies[0] == bodies[1], bodies
    assert server_replies[0]["id"] == server_replies[1]["id"]
    screenshot(page, "food-pending-dark-360")
    page.unroute(pattern, lose_response)
    page.reload()
    page.locator('nav [data-go="food"]').click()
    page.locator('[data-act="food-tab"][data-t="ready"]').click()
    page.locator("#pendingDishOrders button").click()
    page.locator("#retryOrderBtn").click()
    expect(page.locator("#pendingOrderForm")).to_have_count(0)
    expect(page.locator("#pendingDishOrders button")).to_have_count(0)
    feed = api(buyer, "GET", "/feed")
    orders = [p for p in feed["posts"] if p.get("fromDish") == dish]
    assert len(orders) == 1 and orders[0]["id"] == server_replies[0]["id"], orders
    listing = next(p for p in feed["posts"] if p["id"] == dish)
    assert listing["items"][0]["left"] == 0
    screenshot(page, "food-confirmed-dark-360")

    destination = {"lat": 28.4231, "lng": 77.38917, "name": "Test Metro"}
    trip = api(seller, "POST", "/trips", {"to": destination, "inMin": 10, "detourKm": 3})["id"]
    ride = api(buyer, "POST", "/rides/book", {"to": destination, "inMin": 0, "flex": 30, "trips": [trip]})["legs"][0]
    api(seller, "POST", f"/posts/{ride}/respond", {"accept": True})
    driver_page = seller.new_page()
    driver_page.on("pageerror", lambda err: errors.append(str(err)))
    driver_page.goto(BASE)
    driver_page.locator('nav [data-go="bike"]').click()
    driver_page.locator(f'[data-act="pay-gotcash"][data-pid="{ride}"]').click()
    card = driver_page.locator(f'article:has([data-pid="{ride}"])').first
    expect(card).to_contain_text("Payment received")
    expect(card).to_contain_text("The ride stays booked")
    ride_data = next(p for p in api(buyer, "GET", "/feed")["posts"] if p["id"] == ride)
    assert ride_data["status"] == "accepted" and ride_data["pay"]["state"] == "confirmed"
    api(buyer, "POST", f"/posts/{ride}/messages", {"with": seller_id, "body": "Waiting at the gate"})
    screenshot(driver_page, "ride-paid-active-dark-360")
    driver_page.emulate_media(color_scheme="light")
    screenshot(driver_page, "ride-paid-active-light-360")
    page.locator('nav [data-go="bike"]').click()
    page.locator(f'[data-act="done"][data-pid="{ride}"]').click()
    expect(page.locator(f'article:has([data-pid="{ride}"])').first).to_contain_text("completed")
    assert next(p for p in api(buyer, "GET", "/feed")["posts"] if p["id"] == ride)["status"] == "done"
    assert not errors, errors
    print(json.dumps({"passed": True, "lost_response_requests": len(bodies), "food_orders_created": len(orders), "ride_paid_active_chat_and_done": True, "width": 360, "themes": ["dark", "light"], "page_errors": errors}))
    browser.close()
