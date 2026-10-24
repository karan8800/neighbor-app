"""Local browser regressions for map selection and truthful notification status.

Run against a disposable DEV_MODE API on localhost:8089. Geo/provider responses are
controlled by the test; no paid map service or actual push notification is used.
"""
import json
import os
from pathlib import Path
import secrets
import sys
from urllib.parse import urlparse, parse_qs
from playwright.sync_api import sync_playwright, expect

BASE = os.environ.get('NEIGHBOR_TEST_URL', 'http://localhost:8089')
assert urlparse(BASE).hostname in ('localhost', '127.0.0.1'), 'Disposable local server only'
OUT = Path(sys.argv[1]) if len(sys.argv) > 1 else None
if OUT:
    OUT.mkdir(parents=True, exist_ok=True)

# A small local Leaflet contract fixture exercises the production loaded-map branch,
# its movement listeners and actual pointer gestures without CDN or tile requests.
LEAFLET_FIXTURE = r'''() => {
  const layer = () => ({addTo() { return this; }});
  window.L = {
    map(element) {
      const handlers = new Map();
      let center = {lat:0,lng:0}, zoom = 5, drag = null, removed = false;
      const emit = type => { if (!removed) for (const fn of handlers.get(type) || []) fn(); };
      const map = {
        setView(point, nextZoom) {
          emit('movestart'); center = {lat:point[0],lng:point[1]}; zoom = nextZoom;
          emit('moveend'); return this;
        },
        getCenter: () => ({...center}), getZoom: () => zoom,
        on(type, fn) { handlers.set(type, [...(handlers.get(type) || []), fn]); return this; },
        invalidateSize() {}, remove() { removed = true; }
      };
      element.addEventListener('pointerdown', event => {
        drag = {x:event.clientX,y:event.clientY,center:{...center}};
        element.setPointerCapture(event.pointerId); emit('movestart');
      });
      element.addEventListener('pointermove', event => {
        if (drag) center = {
          lat:drag.center.lat + (drag.y-event.clientY)/10000,
          lng:drag.center.lng + (drag.x-event.clientX)/10000
        };
      });
      element.addEventListener('pointerup', () => { if (drag) { drag = null; emit('moveend'); } });
      window.fixtureMap = map;
      return map;
    },
    tileLayer: layer, circle: layer, marker: layer, divIcon: options => options
  };
}'''


def api(ctx, method, path, body):
    response = ctx.request.fetch(BASE + '/v1' + path, method=method, data=body,
                                 headers={'X-Requested-With': 'neighbor', 'Origin': BASE})
    assert response.ok, (path, response.status, response.text())
    return response.json()


with sync_playwright() as pw:
    browser = pw.chromium.launch(executable_path=os.environ.get('NEIGHBOR_CHROME') or None,
                                 headless=True, args=['--disable-gpu'])
    context = browser.new_context(viewport={'width': 360, 'height': 800}, color_scheme='dark')
    phone = '+9197' + str(secrets.randbelow(100_000_000)).zfill(8)
    code = api(context, 'POST', '/auth/otp', {'phone': phone})['devCode']
    step = api(context, 'POST', '/auth/verify', {'phone': phone, 'code': code})
    api(context, 'POST', '/auth/pin', {'ticket': step['ticket'], 'pin': '4826'})
    api(context, 'PATCH', '/me', {'nick': 'Map tester', 'area': 'Test area', 'lat': 28.4231, 'lng': 77.3381})
    page = context.new_page()
    errors = []
    page.on('pageerror', lambda error: errors.append(str(error)))
    # Expose existing closures only in this intercepted test response, never production code.
    def harness(route):
        response = route.fetch()
        source = response.text()
        at = source.rfind('boot();')
        assert at > 0
        bridge = '''window.S = S; window.pinPicker = pinPicker; window.closeSheet = closeSheet;
          window.PUSH = PUSH; window.LS = LS; window.pushSheet = pushSheet;
          window.pushCoordinator = pushCoordinator;
          Object.defineProperty(window, 'getGPS', {get:()=>getGPS, set:value=>getGPS=value});\n'''
        route.fulfill(response=response, body=source[:at] + bridge + source[at:])
    page.route(BASE + '/', harness)
    # Prove the map's explicit fallback works when the map library cannot load.
    page.route('**/leaflet/1.9.4/**', lambda route: route.abort())
    held = []

    def reverse(route):
        lat = float(parse_qs(urlparse(route.request.url).query)['lat'][0])
        if abs(lat - 28.43111) < 0.000001:
            route.fulfill(status=503, json={'error': {'code': 'geo_down', 'message': 'Address lookup unavailable.'}})
            return
        if abs(lat - 28.42311) < 0.000001:
            held.append(route)
            return
        route.fulfill(json={'n': 'New selected gate', 'label': 'New selected gate', 'full': 'New gate address', 'lat': lat, 'lng': 77.3382})

    page.route('**/v1/geo/reverse?*', reverse)
    page.route('**/v1/geo/search?*', lambda route: route.fulfill(json={'items': [
        {'n': 'दिल्ली गेट', 't': 'Delhi', 'lat': 28.42411, 'lng': 77.3382}]}))
    page.goto(BASE, wait_until='domcontentloaded')
    page.wait_for_function('() => S.mode === "live"')
    page.evaluate('''() => {
      window.mapResults = []; window.mapCancels = 0;
      pinPicker({title:'Choose delivery location', start:{lat:28.42311,lng:77.3381}},
        value => mapResults.push(value), () => mapCancels++);
    }''')
    expect(page.locator('#ppMsg')).to_be_visible()
    page.wait_for_function('() => document.querySelector("#ppAddr").textContent.includes("Finding")')
    # Let the initial reverse request start, then choose a different point.
    page.wait_for_timeout(450)
    assert len(held) == 1
    page.locator('summary', has_text='Paste coordinates instead').click()
    page.locator('#ppPaste').fill('28.42411,77.3382')
    page.locator('#ppPaste').dispatch_event('change')
    expect(page.locator('#ppAddr')).to_contain_text('New selected gate')
    held.pop().fulfill(json={'n': 'Old gate', 'label': 'Old gate', 'full': 'OLD ADDRESS'})
    page.wait_for_timeout(100)
    expect(page.locator('#ppAddr')).not_to_contain_text('Old gate')
    # Confirm before a new lookup finishes: the previous address must not be attached.
    page.evaluate('''() => {
      const input = document.querySelector('#ppPaste'); input.value = '28.42511,77.3383';
      input.dispatchEvent(new Event('change')); document.querySelector('#ppDone').click();
    }''')
    result = page.evaluate('mapResults[0]')
    assert result['lat'] == 28.42511 and result['lng'] == 77.3383 and result['full'] == '', result
    # Delayed GPS cannot overwrite a pasted point; closing an old picker cannot alter a new one.
    page.evaluate('''() => {
      window.realGPS = getGPS; getGPS = () => new Promise(resolve => window.finishGPS = resolve);
      pinPicker({start:{lat:28.4232,lng:77.3381}}, value => mapResults.push(value));
    }''')
    page.locator('#ppMe').click()
    page.locator('summary', has_text='Paste coordinates instead').click()
    page.locator('#ppPaste').fill('28.42611,77.3384')
    page.locator('#ppPaste').dispatch_event('change')
    page.evaluate('finishGPS({lat:28.43,lng:77.34,acc:10})')
    page.locator('#ppDone').click()
    assert page.evaluate('mapResults[1].lat') == 28.42611
    page.evaluate('() => { getGPS = realGPS; }')
    page.evaluate('pinPicker({start:{lat:28.4233,lng:77.3381}}, () => {})')
    page.locator('#ppSearch').fill('दिल्ली')
    expect(page.locator('#ppSearch-list')).to_contain_text('दिल्ली गेट')
    page.locator('#ppSearch').fill('')
    expect(page.locator('#ppSearch-list')).not_to_contain_text('दिल्ली गेट')
    if OUT:
        page.screenshot(path=str(OUT / 'map-fallback-dark-360.png'), animations='disabled', timeout=60000)
    page.evaluate('closeSheet()')
    # A saved name is user data, and remains usable when reverse lookup cannot answer.
    page.evaluate('''() => {
      pinPicker({title:'Edit destination', start:{lat:28.43111,lng:77.3385},
                 name:'Saved station gate', needName:true}, value => mapResults.push(value));
    }''')
    page.wait_for_function('() => document.querySelector("#ppAddr").textContent.includes("Pinned spot")')
    expect(page.locator('#ppName')).to_have_value('Saved station gate')
    page.locator('#ppDone').click()
    saved = page.evaluate('mapResults[2]')
    assert saved['name'] == 'Saved station gate' and saved['lat'] == 28.43111 and saved['full'] == '', saved
    # Load the local fixture through loadLeaflet's normal existing-library path. The India
    # overview must not be accepted until an actual gesture or other intentional choice.
    page.evaluate(LEAFLET_FIXTURE)
    page.evaluate('''() => {
      window.mapUser = S.me; S.me = {...S.me, lat:null, lng:null};
      pinPicker({}, value => mapResults.push(value));
    }''')
    page.wait_for_function('() => !!window.fixtureMap')
    assert page.evaluate('fixtureMap.getZoom()') == 5
    page.locator('#ppDone').click()
    assert page.evaluate('mapResults.length') == 3
    bounds = page.locator('#ppMap').bounding_box()
    assert bounds
    x, y = bounds['x'] + bounds['width'] / 2, bounds['y'] + bounds['height'] / 2
    page.mouse.move(x, y)
    page.mouse.down()
    expect(page.locator('#ppDone')).to_be_disabled()
    page.mouse.move(x + 35, y - 25, steps=3)
    page.evaluate('document.querySelector("#ppDone").click()')
    assert page.evaluate('mapResults.length') == 3, 'disabled confirmation accepted a moving map'
    page.mouse.up()
    expect(page.locator('#ppDone')).to_be_enabled()
    final_center = page.evaluate('fixtureMap.getCenter()')
    if OUT:
        page.screenshot(path=str(OUT / 'map-loaded-fixture-dark-360.png'), animations='disabled', timeout=60000)
    page.locator('#ppDone').click()
    dragged = page.evaluate('mapResults[3]')
    assert dragged['lat'] == round(final_center['lat'], 5) and dragged['lng'] == round(final_center['lng'], 5), dragged
    assert dragged['lat'] != 22.6 and dragged['lng'] != 79.0, dragged
    page.evaluate('() => { S.me = mapUser; delete window.mapUser; }')
    # Render actual retry UI; coordinator transitions are separately tested in test_push.cjs.
    page.evaluate('''() => {
      Object.defineProperty(Notification, 'permission', {configurable:true, get:()=>'granted'});
      PUSH.ok = true; LS.set('push','on');
      PUSH.state = 'retrying'; pushSheet();
    }''')
    expect(page.locator('#pushSheetMark')).to_contain_text('retry automatically')
    expect(page.get_by_role('button', name='Retry now')).to_be_visible()
    assert 'On.' not in page.locator('#pushSheetMark').inner_text()
    assert page.evaluate('document.documentElement.scrollWidth <= innerWidth')
    if OUT:
        page.screenshot(path=str(OUT / 'push-retry-dark-360.png'), animations='disabled', timeout=60000)
    page.emulate_media(color_scheme='light')
    if OUT:
        page.screenshot(path=str(OUT / 'push-retry-light-360.png'), animations='disabled', timeout=60000)
    assert not errors, errors
    browser.close()
    print(json.dumps({'passed': True, 'map_stale_response': True, 'map_gps_race': True,
                      'map_failure_fallback': True, 'hindi_search': True,
                      'saved_destination_name': True, 'loaded_map_drag': True,
                      'moving_map_confirmation_blocked': True, 'default_center_requires_selection': True,
                      'notification_retry_ui': True, 'width': 360, 'page_errors': errors}))
