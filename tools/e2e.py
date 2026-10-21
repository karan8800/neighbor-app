"""Browser end-to-end test: two neighbors complete a food deal through the real server.

Needs the API running in DEV_MODE on http://localhost:8080 (OTP codes are shown on screen).
Run: python3 tools/e2e.py [screenshot_dir]
"""
import re, sys
from playwright.sync_api import sync_playwright, expect

BASE = "http://localhost:8080"
PIN = "4826"
SHOTS = sys.argv[1] if len(sys.argv) > 1 else None
errors = []


def shot(page, name):
    if SHOTS:
        page.screenshot(path=f"{SHOTS}/{name}.png", full_page=False)


def login(ctx, phone, name, area):
    page = ctx.new_page()
    page.on("console", lambda m: m.type == "error" and errors.append(f"{name}: {m.text}"))
    page.on("pageerror", lambda e: errors.append(f"{name}: {e}"))
    page.goto(BASE)
    page.fill("#phIn", phone)
    page.click("#loginBtn")
    hint = page.locator("#loginHint")
    expect(hint).to_contain_text("Test mode code")
    code = re.search(r"code: (\d{6})", hint.inner_text()).group(1)
    page.fill("#codeIn", code)
    page.click("#loginBtn")
    page.wait_for_selector("#pin1")  # step 2: the account PIN
    page.fill("#pin1", PIN)
    if page.locator("#pin2").count():  # new account: create it
        page.fill("#pin2", PIN)
    page.click("#pinBtn")
    page.wait_for_selector("#locForm, .hm-top")
    if page.locator("#locForm").count():  # first login: set up the profile
        if page.locator("#l_nick").get_attribute("readonly") is None:  # admins keep the admin name
            page.fill("#l_nick", name)
        page.click("#l_gps")  # browser location (set per context below); area name comes from the server
        page.wait_for_timeout(1500)
        page.click("#locForm button[type=submit]")
        page.wait_for_selector("#locForm", state="detached")
    expect(page.locator("#hmTitle")).to_contain_text("neighbors")
    return page


def toast_text(page):
    t = page.locator(".toast")
    t.wait_for(timeout=5000)
    return t.inner_text()


with sync_playwright() as p:
    browser = p.chromium.launch()
    geo = lambda lat, lng: {"geolocation": {"latitude": lat, "longitude": lng, "accuracy": 20}, "permissions": ["geolocation"]}
    asha_ctx = browser.new_context(viewport={"width": 420, "height": 900}, **geo(12.9121, 77.6446))
    ravi_ctx = browser.new_context(viewport={"width": 420, "height": 900}, **geo(12.9177, 77.6238))
    admin_ctx = browser.new_context(viewport={"width": 1100, "height": 900}, **geo(12.9352, 77.6245))

    asha = login(asha_ctx, "9876543210", "Asha", "HSR Layout")
    ravi = login(ravi_ctx, "9876543211", "Ravi", "Silk Board")
    shot(asha, "01-home")

    # Asha posts a food request with a private landmark
    asha.click('nav [data-go="food"]')
    asha.click('[data-act="food-tab"][data-t="ask"]')
    asha.fill("#title", "Dal rice, home style")
    asha.fill("#note", "Less spicy please")
    asha.fill("#price", "150")
    asha.fill("#landmark", "Sunrise Apartments, Block B, flat 302")
    asha.click("#askForm button[type=submit]")
    print("post:", toast_text(asha))
    expect(asha.locator("#mine")).to_contain_text("Dal rice")
    expect(asha.locator("#mine")).to_contain_text("Sunrise Apartments")

    # Ravi sees it (live), but not the landmark, and makes an offer
    ravi.click('nav [data-go="food"]')
    ravi.click('[data-act="food-tab"][data-t="ask"]')
    expect(ravi.locator("#list")).to_contain_text("Dal rice", timeout=8000)
    assert "Sunrise" not in ravi.locator("#list").inner_text(), "landmark leaked before acceptance"
    ravi.click('#list [data-act="offer"]')
    ravi.fill("#o_price", "130")
    ravi.select_option("#o_eta", "45")
    ravi.fill("#o_note", "Fresh rotis too")
    ravi.click("#offerForm button[type=submit]")
    print("offer:", toast_text(ravi))

    # Asha gets the offer without reloading and accepts it
    expect(asha.locator("#mine .offer")).to_contain_text("₹130", timeout=8000)
    shot(asha, "02-offers")
    asha.click('#mine [data-act="accept-offer"]')
    print("accept:", toast_text(asha))

    # Ravi now sees the delivery details and posts a cooking step
    expect(ravi.locator("#list")).to_contain_text("Sunrise Apartments", timeout=8000)
    ravi.click('#list [data-act="track"]')
    ravi.select_option("#t_stage", "cooking")
    ravi.fill("#t_note", "Dal is on the stove")
    ravi.click("#trackForm button[type=submit]")
    print("track:", toast_text(ravi))
    expect(asha.locator("#mine .track")).to_contain_text("Cooking", timeout=8000)
    expect(asha.locator("#mine .track")).to_contain_text("Dal is on the stove")
    shot(asha, "03-tracking")

    # chat both ways
    asha.click('#mine [data-act="chat"]')
    asha.fill("#msgIn", "Hi Ravi! Thank you")
    asha.click("#sendBtn")
    ravi.click('nav [data-go="chats"]')
    ravi.click("#convs .conv")
    expect(ravi.locator("#msgs")).to_contain_text("Hi Ravi! Thank you", timeout=8000)
    ravi.fill("#msgIn", "Ready in 30 minutes")
    ravi.click("#sendBtn")
    expect(asha.locator("#msgs")).to_contain_text("Ready in 30 minutes", timeout=8000)
    shot(asha, "04-chat")
    asha.click('#chatHead [data-act="close-sheet"]')
    ravi.click('#chatHead [data-act="close-sheet"]')

    # cash payment: Asha marks paid, Ravi confirms
    asha.click('#mine [data-act="pay-cash"]')
    print("pay:", toast_text(asha))
    ravi.click('nav [data-go="food"]')
    ravi.click('#list [data-act="pay-confirm"]', timeout=8000)
    print("confirm:", toast_text(ravi))
    expect(asha.locator("#mine .pay")).to_contain_text("Order completed", timeout=8000)

    # admin panel
    admin = login(admin_ctx, "9999900001", "Boss", "Koramangala 5th Block")
    admin.click("#admBtn")
    expect(admin.locator("#admStats")).to_contain_text("Neighbors", timeout=8000)
    expect(admin.locator("#admPosts")).to_contain_text("Dal rice")
    shot(admin, "05-admin")

    browser.close()

print("console errors:", errors or "none")
print("E2E PASSED")
