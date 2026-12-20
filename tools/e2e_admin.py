"""Admin workspace regression against a disposable local DEV_MODE server only.

Start with OWNER_PHONES=+919999900001 and DEV_SHOW_ADMIN_OTP=true. No production
data, real payment or notification service is used. Optional argument saves screenshots.
"""
import os
import re
from pathlib import Path
import secrets
import sys
import time
from urllib.parse import urlparse

from playwright.sync_api import sync_playwright, expect

BASE = os.environ.get('NEIGHBOR_TEST_URL', 'http://127.0.0.1:8089')
assert urlparse(BASE).hostname in ('localhost', '127.0.0.1'), 'Disposable local API only'
OWNER = os.environ.get('NEIGHBOR_TEST_OWNER_PHONE', '+919999900001')
OUT = Path(sys.argv[1]) if len(sys.argv) > 1 else None
if OUT:
    OUT.mkdir(parents=True, exist_ok=True)
HEADERS = {'X-Requested-With': 'neighbor', 'Origin': BASE}
PIN = '4826'


def api(context, method, path, body=None):
    response = context.request.fetch(BASE + '/v1' + path, method=method, data=body, headers=HEADERS)
    assert response.ok, (path, response.status, response.text())
    return response.json()


def login(context, phone, name):
    code = api(context, 'POST', '/auth/otp', {'phone': phone})['devCode']
    step = api(context, 'POST', '/auth/verify', {'phone': phone, 'code': code})
    api(context, 'POST', '/auth/pin', {'ticket': step['ticket'], 'pin': PIN})
    return api(context, 'PATCH', '/me', {'nick': name, 'area': 'Admin test area', 'lat': 28.423, 'lng': 77.338})


def phone():
    return '+9196' + str(secrets.randbelow(100_000_000)).zfill(8)


def tab(page, name):
    page.locator('#admTabs').get_by_role('button', name=name, exact=True).click()
    expect(page.locator('#admPanel')).not_to_contain_text('Loading records…')


def confirm(page, reason):
    expect(page.locator('#admConfirmForm')).to_be_visible()
    page.locator('#admReason').fill(reason)
    page.locator('#admConfirmForm').get_by_role('button', name='Confirm change').click()
    expect(page.locator('#admConfirmForm')).to_have_count(0)


def fits(page):
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'), 'Page overflows phone width'
    assert page.evaluate("Array.from(document.querySelectorAll('.sheet')).every(e => e.getBoundingClientRect().right <= innerWidth)"), 'Sheet overflows phone width'


with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.environ.get('NEIGHBOR_CHROME') or None,
                                 headless=True, args=['--disable-gpu'])
    owner = browser.new_context(viewport={'width': 360, 'height': 800}, color_scheme='dark')
    customer = browser.new_context()
    staff = browser.new_context(viewport={'width': 360, 'height': 800}, color_scheme='dark')
    customer_phone, staff_phone = phone(), phone()
    marker = 'CustomerAudit' + secrets.token_hex(3)
    login(owner, OWNER, 'Owner fixture')
    access = api(owner, 'GET', '/admin/access')
    assert access['role'] == 'owner', 'Configure this disposable server with the documented test owner'
    # Local debugging can reuse a fixture already created by this suite, avoiding
    # another 3.5 minutes of rate-limited seeding. CI always creates fresh records.
    reuse = os.environ.get('NEIGHBOR_ADMIN_REUSE_FIXTURE') == '1'
    if reuse:
        candidates = api(owner, 'GET', '/admin/users?q=CustomerAudit&limit=100')['items']
        fixture = next(u for u in candidates if u['posts'] == 26)
        marker, customer_phone = fixture['nick'], fixture['phone']
    me = login(customer, customer_phone, marker)
    staff_me = login(staff, staff_phone, 'Support fixture')
    # Twenty-six records catch accidental first-page-only history/search implementations.
    posts = []
    if reuse:
        previous = api(owner, 'GET', '/admin/users/' + me['id'] + '?limit=100')['posts']
        posts = [p['id'] for p in sorted(previous, key=lambda p: p['title'])]
        last = next(p for p in previous if p['id'] == posts[-1])
        if last.get('hidden'):
            api(owner, 'POST', '/admin/posts/' + last['id'], {'action': 'unhide', 'reason': 'Restore local browser test fixture'})
    else:
        for index in range(26):
            if index:
                time.sleep(8.1)  # Exercise the real 7.5 posts/minute policy, without bypassing it.
            posts.append(api(customer, 'POST', '/posts', {'kind': 'food', 'title': f'{marker} meal {index:02d}',
                         'plates': 1, 'until': 'Within 2 hours', 'price': 80})['id'])
            if index < 25:
                api(customer, 'POST', '/posts/' + posts[-1] + '/actions', {'action': 'close'})
    page = owner.new_page()
    errors = []
    page.on('pageerror', lambda error: errors.append(str(error)))
    # Existing browser session and fresh /#admin links must land directly in the panel.
    page.goto(BASE + '/#admin')
    expect(page.locator('#admTabs')).to_contain_text('Customers', timeout=20000)
    expect(page.locator('#admIdentity')).to_contain_text('owner')
    fits(page)
    if OUT:
        page.screenshot(path=str(OUT / 'admin-overview-360-dark.png'), full_page=True)
    tab(page, 'Customers')
    page.locator('#admSearch').fill(customer_phone)
    expect(page.locator('#admPager')).to_contain_text('1–1 of 1')
    expect(page.locator('#admRows')).to_contain_text(customer_phone)
    expect(page.locator('#admRows')).to_contain_text(marker)
    page.locator('#admRows').get_by_role('button', name='View customer').click()
    expect(page.locator('.sheet')).to_contain_text(customer_phone)
    expect(page.locator('.sheet')).to_contain_text('1–25 of 26')
    page.locator('.sheet').get_by_role('button', name='Next', exact=True).click()
    expect(page.locator('.sheet')).to_contain_text('26–26 of 26')
    expect(page.locator('.sheet')).to_contain_text(f'{marker} meal 00')
    fits(page)
    if OUT:
        page.screenshot(path=str(OUT / 'admin-customer-360-dark.png'), full_page=True)
    page.locator('.sheet').get_by_role('button', name='Close', exact=True).click()
    tab(page, 'Orders')
    page.locator('#admSearch').fill(marker)
    expect(page.locator('#admPager')).to_contain_text('1–25 of 26')
    page.locator('#admPager').get_by_role('button', name='Next').click()
    expect(page.locator('#admPager')).to_contain_text('26–26 of 26')
    page.locator('#admSearch').fill(f'{marker} meal 25')
    expect(page.locator('#admPager')).to_contain_text('1–1 of 1')
    page.locator('#admRows').get_by_role('button', name='View order').click()
    expect(page.locator('.sheet').get_by_role('button', name='Delete', exact=False)).to_have_count(0)
    page.locator('.sheet').get_by_role('button', name='Hide', exact=True).click()
    page.locator('#admConfirmForm').get_by_role('button', name='Confirm change').click()
    expect(page.locator('#admConfirmForm')).to_be_visible()
    confirm(page, marker + ' verified content moderation')
    records = api(owner, 'GET', '/admin/posts?q=' + posts[-1])
    assert records['posts'][0]['hidden'] is True
    tab(page, 'Activity')
    page.locator('#admSearch').fill(posts[-1])
    expect(page.locator('#admRows')).to_contain_text('admin.post.hide')
    expect(page.locator('#admRows')).to_contain_text(marker + ' verified content moderation')
    tab(page, 'Payments')
    page.locator('#admFilter_mode').select_option('reviews')
    expect(page.locator('#admRows')).to_contain_text('Needs reconciliation')
    tab(page, 'Staff')
    tab(page, 'Settings')
    expect(page.locator('#admForm')).to_be_visible()
    # The food app switch: off by default, the Owner turns it on and off with a reason, the server agrees.
    switch = page.locator('#admFoodSwitch')
    expect(switch).to_contain_text('Off')
    switch.get_by_role('button', name='Turn food app on').click()
    expect(page.locator('#admConfirmForm')).to_contain_text('empty list')
    confirm(page, marker + ' food app switch on')
    expect(switch).to_contain_text('On')
    assert api(owner, 'GET', '/admin/services')['services']['food'] is True
    assert api(owner, 'GET', '/feed?kind=home')['config']['food'] is True
    fits(page)
    if OUT:
        page.screenshot(path=str(OUT / 'admin-food-switch-on.png'), full_page=True)
    switch.get_by_role('button', name='Turn food app off').click()
    confirm(page, marker + ' food app switch off')
    expect(switch).to_contain_text('Off')
    assert api(owner, 'GET', '/admin/services')['services']['food'] is False
    page.set_viewport_size({'width': 1280, 'height': 900})
    fits(page)
    if OUT:
        page.screenshot(path=str(OUT / 'admin-settings-desktop-dark.png'), full_page=True)
    # Staff join by invitation only: the panel can't turn a customer into staff directly.
    direct = owner.request.fetch(BASE + '/v1/admin/users/' + staff_me['id'], method='POST', headers=HEADERS,
        data={'action': 'set_role', 'role': 'support', 'reason': marker + ' direct grant must be refused'})
    assert direct.status == 409 and direct.json()['error']['code'] == 'invite_only', direct.text()
    # Invite only support, accept as that person, log in again (which opens the panel), then prove
    # actual server contact redaction and capability-driven UI, not just hidden buttons.
    invite = api(owner, 'POST', '/admin/staff/invites', {'userId': staff_me['id'], 'role': 'support',
        'reason': marker + ' least privilege support test'})
    assert api(staff, 'POST', '/staff/invite/accept', {'code': invite['code']})['role'] == 'support'
    login(staff, staff_phone, 'Support fixture')
    data = api(staff, 'GET', '/admin/users?q=' + marker)
    assert data['items'] and customer_phone not in str(data['items'])
    denied = staff.request.get(BASE + '/v1/admin/finance', headers=HEADERS)
    assert denied.status == 403
    staff_page = staff.new_page()
    staff_page.on('pageerror', lambda error: errors.append(str(error)))
    staff_page.goto(BASE + '/#admin')
    expect(staff_page.locator('#admTabs')).to_contain_text('Customers', timeout=20000)
    expect(staff_page.locator('#admTabs').get_by_role('button', name='Settings', exact=True)).to_have_count(0)
    expect(staff_page.locator('#admTabs').get_by_role('button', name='Payments', exact=True)).to_have_count(0)
    tab(staff_page, 'Orders')
    staff_page.locator('#admSearch').fill(posts[0])
    expect(staff_page.locator('#admPager')).to_contain_text('1–1 of 1')
    staff_page.locator('#admRows').get_by_role('button', name='View order').click()
    expect(staff_page.locator('.sheet').get_by_role('button', name='Edit text', exact=True)).to_have_count(0)
    expect(staff_page.locator('.sheet').get_by_role('button', name='Close request', exact=True)).to_have_count(0)
    fits(staff_page)
    # Explicit lock removes visible PII; opening again asks for the account PIN.
    page.locator('.admin-top-actions').get_by_role('button', name='Lock panel').click()
    expect(page.locator('#admPanel')).to_have_count(0)
    page.locator('#admBtn').click()
    expect(page.locator('.sheet')).to_contain_text('Admin panel locked')
    page.locator('#pinIn').fill(PIN)
    page.locator('#pinBtn').click()
    expect(page.locator('#admTabs')).to_contain_text('Customers')
    # Food desk (/ops): its own page with a policy that allows nothing from outside. Tabs follow the role.
    ops = owner.new_page()
    ops.on('pageerror', lambda error: errors.append(str(error)))
    ops.on('console', lambda message: errors.append(message.text) if message.type == 'error' else None)
    response = ops.goto(BASE + '/ops')
    assert "default-src 'none'" in response.headers['content-security-policy'], response.headers
    expect(ops.locator('#tabs')).to_contain_text('Team', timeout=20000)
    expect(ops.locator('.tile')).to_have_count(6)
    fits(ops)
    # Reels review: the tab is there for the Owner and says plainly when no video bucket is connected.
    ops.locator('#tabs').get_by_role('button', name='Reels', exact=True).click()
    expect(ops.locator('#root')).to_contain_text('Video storage is not connected')
    expect(ops.locator('#root')).to_contain_text('No reel is waiting')
    ops.get_by_role('button', name='Live', exact=True).click()
    expect(ops.locator('#root')).to_contain_text('No reel is live yet.')
    fits(ops)
    ops.locator('#tabs').get_by_role('button', name='Orders', exact=True).click()
    expect(ops.locator('#root')).to_contain_text('Nothing needs a person right now.')
    ops.locator('#tabs').get_by_role('button', name='Team', exact=True).click()
    ops.locator('#invWho').fill(phone())
    ops.locator('#invReason').fill('Browser test invite')
    ops.get_by_role('button', name='Create invite').click()
    expect(ops.locator('.code')).to_have_text(re.compile(r'^[A-Z2-9]{4}-[A-Z2-9]{4}$'))
    fits(ops)
    ops.get_by_role('button', name='Done').click()
    ops.get_by_role('button', name='Cancel invite').first.click()
    ops.locator('#actReason').fill('Browser test clean-up')
    ops.locator('#actBtn').click()
    expect(ops.locator('#root .row').first).to_contain_text('revoked', ignore_case=True)
    staff_ops = staff.new_page()
    staff_ops.on('pageerror', lambda error: errors.append(str(error)))
    staff_ops.goto(BASE + '/ops')
    expect(staff_ops.locator('#tabs')).to_contain_text('Orders', timeout=20000)
    expect(staff_ops.locator('#tabs').get_by_role('button', name='Team', exact=True)).to_have_count(0)
    ops.get_by_role('button', name='Lock', exact=True).click()
    expect(ops.locator('#pinForm')).to_be_visible()
    assert errors == [], errors
    print('Admin browser checks passed: owner contacts, 26-record paging/history, search reset, reason/confirm, audit, payment review queue, support denial, PIN lock, food desk page, 360px dark and desktop.')
    browser.close()
