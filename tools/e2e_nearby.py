"""Local-only foreground nearby-location browser regression.

Uses a disposable DEV_MODE API on :8089, Chrome's granted geolocation fixture,
and controlled geocoder responses. No real location, tiles or paid API is used.
"""
import json
import os
from pathlib import Path
import secrets
import sys
from urllib.parse import parse_qs, urlparse

from playwright.sync_api import Error as PlaywrightError, TimeoutError as PlaywrightTimeoutError, sync_playwright, expect

BASE = os.environ.get('NEIGHBOR_TEST_URL', 'http://localhost:8089')
assert urlparse(BASE).hostname in ('localhost', '127.0.0.1'), 'Disposable local API only'
OUT = Path(sys.argv[1]) if len(sys.argv) > 1 else None
if OUT:
    OUT.mkdir(parents=True, exist_ok=True)
HEADERS = {'X-Requested-With': 'neighbor', 'Origin': BASE}
HOME = {'latitude': 28.4231, 'longitude': 77.3381, 'accuracy': 15}
WORK = {'latitude': 28.6231, 'longitude': 77.3381, 'accuracy': 15}
LATE = {'latitude': 28.7231, 'longitude': 77.3381, 'accuracy': 15}


def api(context, method, path, body=None):
    response = context.request.fetch(BASE + '/v1' + path, method=method, data=body, headers=HEADERS)
    assert response.ok, (path, response.status, response.text())
    return response.json()


def login(context, name, point, area):
    phone = '+9196' + str(secrets.randbelow(100_000_000)).zfill(8)
    code = api(context, 'POST', '/auth/otp', {'phone': phone})['devCode']
    step = api(context, 'POST', '/auth/verify', {'phone': phone, 'code': code})
    api(context, 'POST', '/auth/pin', {'ticket': step['ticket'], 'pin': '4826'})
    return api(context, 'PATCH', '/me', {'nick': name, 'area': area,
               'lat': point['latitude'], 'lng': point['longitude']})


def post(context, title):
    return api(context, 'POST', '/posts', {'kind': 'food', 'title': title,
               'plates': 1, 'until': 'Within 2 hours', 'price': 80})['id']


def trigger_feed_and_wait_reload(page, navigations, previous_navigations):
    # The 45s feed timer or the triggered loadFeed() may already call location.reload()
    # right after the other tab changes the cookie; wait for that exact single navigation
    # instead of failing when Runtime.evaluate is torn down by the reload it expects.
    if len(navigations) == previous_navigations:
        try:
            with page.expect_navigation(wait_until='domcontentloaded', timeout=15000):
                try:
                    page.evaluate('() => { setTimeout(() => { void loadFeed(); }, 0); }')
                except PlaywrightError as err:
                    if 'Execution context was destroyed' not in str(err):
                        raise
        except PlaywrightTimeoutError:
            if len(navigations) <= previous_navigations:
                raise
    assert len(navigations) == previous_navigations + 1, navigations[previous_navigations:]


with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.environ.get('NEIGHBOR_CHROME') or None,
                                 headless=True, args=['--disable-gpu'])
    context = browser.new_context(viewport={'width': 360, 'height': 800}, color_scheme='dark',
                                  permissions=['geolocation'], geolocation=HOME)
    home_neighbor = browser.new_context()
    work_neighbor = browser.new_context()
    login(home_neighbor, 'Home neighbor', HOME, 'Home neighborhood')
    login(work_neighbor, 'Work neighbor', WORK, 'Work neighborhood')
    home_post, work_post = post(home_neighbor, 'Home-only food request'), post(work_neighbor, 'Work-only food request')
    initial = login(context, 'Location tester', HOME, 'Saved home')
    page = context.new_page()
    errors, requests, held, responses, navigations, logouts = [], [], [], [], [], []
    page.on('pageerror', lambda error: errors.append(str(error)))
    page.on('request', lambda req: requests.append(req.post_data_json) if req.method == 'PUT' and req.url.endswith('/v1/me/nearby') else None)
    page.on('request', lambda req: logouts.append(req.url) if req.url.endswith('/v1/auth/logout') else None)
    page.on('framenavigated', lambda frame: navigations.append(frame.url) if frame == page.main_frame else None)
    page.on('response', lambda response: responses.append({'status': response.status, 'body': response.json()})
            if response.request.method == 'PUT' and response.url.endswith('/v1/me/nearby') else None)
    # Test response only: expose closures, count browser API calls and control visibility.
    # The clock offset advances the movement throttle without changing sensor/server time.
    def harness(route):
        response = route.fetch()
        source = response.text()
        source = source.replace('now: () => Date.now(), distance:', 'now: () => Date.now() + (window.nearbyClockOffset || 0), distance:')
        source = source.replace('catch { status("retrying"); scheduleRetry(); task.resolve(false); }',
                                'catch (err) { window.nearbyErrors.push(String(err.stack || err)); status("retrying"); scheduleRetry(); task.resolve(false); }')
        source = source.replace('if (!valid(t, task.kind === "gps")) return false;',
                                'window.nearbyErrors.push(String(err.stack || err)); if (!valid(t, task.kind === "gps")) return false;')
        at = source.rfind('boot();')
        assert at > 0
        bridge = '''window.S = S; window.nearbyController = nearbyController;
          window.closeSheet = closeSheet; window.loadFeed = loadFeed;
          window.disconnectForSessionTest = () => {wsStop=true; if(ws){ws.onmessage=null; ws.onclose=null; ws.close(); ws=null;}};
          window.nearbyClockOffset = 0; window.nearbyErrors = [];
          window.fixtureHidden = false;
          Object.defineProperty(document, 'hidden', {configurable:true,get:()=>fixtureHidden});
          Object.defineProperty(document, 'visibilityState', {configurable:true,get:()=>fixtureHidden?'hidden':'visible'});
          window.locationCalls = {get:0,watch:0,clear:0}; window.sensorSamples = [];
          const originalGet = navigator.geolocation.getCurrentPosition.bind(navigator.geolocation);
          const originalWatch = navigator.geolocation.watchPosition.bind(navigator.geolocation);
          const originalClear = navigator.geolocation.clearWatch.bind(navigator.geolocation);
          const recordSample = (source, success) => p => {sensorSamples.push({source,at:Date.now(),timestamp:p.timestamp,lat:p.coords.latitude,accuracy:p.coords.accuracy}); success(p);};
          navigator.geolocation.getCurrentPosition = (success, ...args) => {locationCalls.get++; return originalGet(recordSample('get',success),...args);};
          navigator.geolocation.watchPosition = (success, error, options) => {locationCalls.watch++; return originalWatch(recordSample('watch',success),err=>{sensorSamples.push({source:'watch-error',at:Date.now(),code:err.code,message:err.message}); error(err);},options);};
          navigator.geolocation.clearWatch = (...args) => {locationCalls.clear++; return originalClear(...args);};
          window.setFixtureVisibility = hidden => {fixtureHidden=hidden; document.dispatchEvent(new Event('visibilitychange'));};
          window.holdNextGPSBody = false; window.heldGPSBody = null;
          const originalFetch = window.fetch.bind(window);
          window.fetch = async (url, options) => {
            const response = await originalFetch(url, options);
            if (holdNextGPSBody && String(url).endsWith('/me/nearby') && options?.method === 'PUT' && JSON.parse(options.body || '{}').observedAt) {
              holdNextGPSBody = false;
              const committed = await response.clone().json();
              const delayed = new Promise(resolve => {heldGPSBody = {release:()=>resolve(committed),at:Date.now()};});
              return {ok:response.ok,status:response.status,json:()=>delayed};
            }
            return response;
          };
        '''
        route.fulfill(response=response, body=source[:at] + bridge + source[at:])
    page.route(BASE + '/', harness)

    def reverse(route):
        lat = float(parse_qs(urlparse(route.request.url).query)['lat'][0])
        if abs(lat - LATE['latitude']) < 0.00001:
            held.append(route)
            return
        label = 'Work neighborhood' if lat > 28.5 else 'Home neighborhood'
        route.fulfill(json={'n': label, 'label': label, 'full': label,
                           'lat': lat, 'lng': HOME['longitude']})
    page.route('**/v1/geo/reverse?*', reverse)
    page.route('**/v1/geo/search?*', lambda route: route.fulfill(json={'items': [
        {'n': 'Chosen manual area', 'label': 'Chosen manual area', 't': 'Test neighborhood',
         'lat': HOME['latitude'], 'lng': HOME['longitude']}]}))
    page.goto(BASE)
    expect(page.locator('#locBtn')).to_contain_text('Home neighborhood', timeout=20000)
    page.wait_for_function('(id) => S.posts.has(id)', arg=home_post)
    assert not page.evaluate('(id) => S.posts.has(id)', work_post)
    after = api(context, 'GET', '/me')
    assert after['area'] == 'Saved home' and after['lat'] == initial['lat'] and after['lng'] == initial['lng']
    assert after['nearby']['mode'] == 'auto' and after['nearby']['source'] == 'gps'

    # Real browser geolocation movement changes both the header and server-filtered feed.
    page.evaluate('() => { nearbyClockOffset = 61000; }')
    context.set_geolocation(WORK)
    try:
        expect(page.locator('#locBtn')).to_contain_text('Work neighborhood', timeout=20000)
    except AssertionError:
        print(json.dumps({'stage': 'movement', 'responses': responses, 'requests': requests,
              'browser': page.evaluate('({nearby:S.nearby,calls:locationCalls,samples:sensorSamples,errors:nearbyErrors,status:document.querySelector("#locBtn").title})')}))
        raise
    page.wait_for_function('(id) => S.posts.has(id)', arg=work_post)
    assert not page.evaluate('(id) => S.posts.has(id)', home_post)
    after = api(context, 'GET', '/me')
    assert after['area'] == 'Saved home' and after['lat'] == initial['lat']

    # Profile editing still uses saved home; changing only the name preserves auto mode.
    page.locator('#meBtn').click()
    page.locator('[data-act="profile"]').click()
    expect(page.locator('#l_gpsSt')).to_contain_text('Saved home')
    page.locator('#l_nick').fill('Location tester renamed')
    page.locator('#locForm button[type="submit"]').click()
    expect(page.locator('#locForm')).to_have_count(0)
    after = api(context, 'GET', '/me')
    assert after['area'] == 'Saved home' and after['nearby']['mode'] == 'auto'
    assert abs(after['nearby']['lat'] - WORK['latitude']) < 0.001

    # Hiding cancels the live watcher; returning requests a new sample.
    before = page.evaluate('locationCalls')
    writes = len(requests)
    page.evaluate('setFixtureVisibility(true)')
    assert page.evaluate('locationCalls.clear') > before['clear']
    context.set_geolocation(LATE)
    page.wait_for_timeout(300)
    assert len(requests) == writes
    page.evaluate('setFixtureVisibility(false)')
    page.wait_for_function('(n) => locationCalls.get > n', arg=before['get'])

    # A slow GPS reverse lookup cannot win over the user's explicit manual choice.
    page.locator('#locBtn').click()
    expect(page.get_by_role('heading', name='Nearby area', exact=True)).to_be_visible()
    page.locator('#nearbyCurrent').click()
    page.wait_for_function('() => document.querySelector("#nearbyCurrent").disabled')
    # Allow the geolocation callback to reach the controlled reverse endpoint.
    for _ in range(450):
        if held:
            break
        page.wait_for_timeout(50)
    assert held, ('current location did not reach reverse lookup',
                  page.evaluate('({nearby:S.nearby,calls:locationCalls,samples:sensorSamples,status:document.querySelector("#nearbyStatus").textContent})'), requests)
    history_before = page.evaluate('localStorage.getItem("neighbor:recentPlaces")')
    page.locator('#nearbySearch').fill('Chosen manual')
    expect(page.locator('#nearbySearch-list')).to_contain_text('Chosen manual area')
    page.locator('#nearbySearch-list [role="option"]').first.click()
    # Manual intent aborts its owned in-flight lookup; it must not need the held
    # geocoder response to arrive before it can save the selected area.
    expect(page.locator('#locBtn')).to_contain_text('Chosen manual area', timeout=10000)
    for route in held:
        route.fulfill(json={'label': 'Late GPS must not win', 'n': 'Late GPS must not win',
                           'lat': LATE['latitude'], 'lng': LATE['longitude']})
    expect(page.locator('#locBtn')).to_contain_text('Chosen manual area', timeout=10000)
    assert page.evaluate('localStorage.getItem("neighbor:recentPlaces")') == history_before, 'Private nearby area leaked into recent places'
    expect(page.locator('#nearbyAuto')).not_to_be_checked()
    assert api(context, 'GET', '/me')['nearby']['mode'] == 'manual'
    context.set_geolocation(WORK)
    page.wait_for_timeout(300)
    expect(page.locator('#locBtn')).to_contain_text('Chosen manual area')
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth'), 'Horizontal overflow'
    if OUT:
        page.screenshot(path=str(OUT / 'nearby-manual-dark-360.png'), animations='disabled', timeout=60000)
    page.emulate_media(color_scheme='light')
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
    if OUT:
        page.screenshot(path=str(OUT / 'nearby-manual-light-360.png'), animations='disabled', timeout=60000)
    page.locator('#nearbySaved').click()
    expect(page.locator('#locBtn')).to_contain_text('Saved home')
    final = api(context, 'GET', '/me')
    assert final['nearby']['mode'] == 'manual' and final['nearby']['source'] == 'saved'
    assert final['area'] == 'Saved home' and final['lat'] == initial['lat'] and final['lng'] == initial['lng']

    # Commit a real GPS update, then stall only its response-body consumption.
    # The production15s deadline must release the queue without a page reload;
    # a later manual choice remains authoritative even when the body arrives.
    page.evaluate('() => { holdNextGPSBody = true; }')
    page.locator('#nearbyCurrent').click()
    page.wait_for_function('() => !!heldGPSBody')
    expect(page.locator('#nearbyCurrent')).to_be_enabled(timeout=20000)
    assert page.evaluate('Date.now() - heldGPSBody.at') >= 14000, 'Held body was not guarded by the request deadline'
    page.locator('#nearbySaved').click()
    expect(page.locator('#locBtn')).to_contain_text('Saved home', timeout=10000)
    page.evaluate('heldGPSBody.release()')
    page.wait_for_timeout(200)
    assert api(context, 'GET', '/me')['nearby']['mode'] == 'manual'
    expect(page.locator('#locBtn')).to_contain_text('Saved home')

    # Another browser tab changes the shared cookie while this tab's socket is
    # disconnected. The old tab must restart once, never poll forever or log out
    # the replacement account. Repeat for a new login of the same account.
    other_tab = context.new_page()
    page.evaluate('disconnectForSessionTest()')
    previous_navigations = len(navigations)
    replacement = login(other_tab, 'Other tab account', HOME, 'Other saved area')
    trigger_feed_and_wait_reload(page, navigations, previous_navigations)
    page.wait_for_function('(id) => S.mode === "live" && S.me.id === id', arg=replacement['id'])
    assert len(navigations) == previous_navigations + 1
    assert api(context, 'GET', '/me')['id'] == replacement['id'], 'New account was logged out'
    page.evaluate('disconnectForSessionTest()')
    old_context = page.evaluate('S.nearby.context')
    previous_navigations = len(navigations)
    code = api(other_tab, 'POST', '/auth/otp', {'phone': replacement['phone']})['devCode']
    step = api(other_tab, 'POST', '/auth/verify', {'phone': replacement['phone'], 'code': code})
    api(other_tab, 'POST', '/auth/pin', {'ticket': step['ticket'], 'pin': '4826'})
    current = api(other_tab, 'GET', '/me')
    assert current['nearby']['context'] != old_context
    trigger_feed_and_wait_reload(page, navigations, previous_navigations)
    page.wait_for_function('(value) => S.mode === "live" && S.nearby.context === value', arg=current['nearby']['context'])
    assert len(navigations) == previous_navigations + 1
    assert not logouts, logouts
    assert not errors, errors
    page.evaluate('() => { nearbyController.stop(); disconnectForSessionTest(); }')
    page.unroute_all(behavior='ignoreErrors')
    page.wait_for_timeout(200)
    browser.close()
    print(json.dumps({'passed': True, 'movement_updates_header_and_feed': True,
                      'saved_home_unchanged': True, 'name_only_preserves_auto': True,
                      'background_stops_and_resume_rechecks': True, 'manual_beats_late_gps': True,
                      'saved_area_fallback': True, 'private_selection_not_remembered': True,
                      'other_tab_account_and_session_recovery': True,
                      'held_reverse_cancelled_for_manual': True, 'held_body_deadline_and_recovery': True,
                      'width': 360, 'page_errors': errors}))
