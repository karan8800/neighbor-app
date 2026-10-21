# API (v1)

All endpoints are under `/v1`, take and return JSON, and answer errors as
`{"error": {"code": "...", "message": "..."}}` where `message` is safe to show to users.

**Auth:** the website uses the HttpOnly `nb_session` cookie set at login. Mobile apps send
`Authorization: Bearer <token>` (the token is returned by `/auth/verify`).
**CSRF:** every non-GET request must send `X-Requested-With: neighbor`; cross-site origins are refused.

## Login

| Method | Path | Body | Notes |
|---|---|---|---|
| POST | `/auth/otp` | `{phone}` | 10-digit Indian mobile. 30 s between codes, 5 per hour. In DEV_MODE the response has `devCode`. |
| POST | `/auth/verify` | `{phone, code}` | 5 wrong tries lock the code. Returns `{token, newUser}` and sets the cookie. |
| GET | `/auth/config` | | `{googleClientId, phone}`: which logins the screen offers. |
| POST | `/auth/google` | `{credential, link}` | Google ID token from the Google button. Logs in or signs up; with `link: true` (logged in) adds Google to this account (409 `google_taken`). Every login logs out the account's other devices (they get 401 `signed_out_elsewhere`). |
| POST | `/auth/pin` | `{ticket, pin}` | Step 2 of every login. `/auth/verify` and `/auth/google` return `{step: "pin" or "set_pin", ticket, canEmail, email}`; this creates or checks the PIN and returns `{token, newUser}`. Wrong: 400 `pin_wrong`; 5 wrong: 429 `pin_locked`. |
| POST | `/auth/pin/forgot` | `{ticket}` | Emails a 6-digit code to the account. |
| POST | `/auth/pin/forgot/verify` | `{ticket, code}` | Right code → `{step: "set_pin"}`; then `/auth/pin` with the new PIN. |
| PUT | `/me/pin` | `{current, pin}` | Change the PIN while logged in. |
| POST | `/auth/logout` | | Deletes the session. |

## Me

| Method | Path | Body |
|---|---|---|
| GET | `/me` | |
| PATCH | `/me` | `{nick, area, lat, lng, upi}`; location stored rounded to ~100 m |
| POST | `/me/dues` | `{amount}`: "I've paid my commission"; can't exceed what is owed |
| GET | `/feed` | Everything the person may see: nearby open posts (3 km), their own posts and deals, people, config, earnings |
| GET | `/ws` | WebSocket. Server sends `{type:"changed", post}` and `{type:"message", post, hid, msg}` |

## Posts

| Method | Path | Body | Who |
|---|---|---|---|
| POST | `/posts` | `{kind, title, details, price, ...}`: bike `{lat,lng,area,toName,toLat,toLng,when}`, food `{plates,until,drop}`, rent `{dur}`, sell `{cond}` | anyone (5 open per section, 1 per 8 s) |
| POST | `/posts/{id}/actions` | `{action: close\|done\|reopen\|choose\|rate\|drop, helper, stars, drop}` | poster only |
| PUT | `/posts/{id}/offer` | food `{price, eta, note}`; bike/rent `{note}` | anyone but the poster |
| DELETE | `/posts/{id}/offer` | | the offerer |
| POST | `/posts/{id}/track` | `{stage, note, eta, photo}` | the chosen cook; stages only move forward |
| POST | `/posts/{id}/pay` | payer `{role:"payer", method, ref}`; receiver `{role:"payee", state: confirmed\|notreceived}` | the two people in the deal; fee is set by the server |
| GET | `/posts/{id}/messages?with=` | | poster (with = helper id) or that helper |
| POST | `/posts/{id}/messages` | `{with, body}` | same |
| POST | `/uploads` | raw image body (JPG/PNG/WebP, max 6 MB) | logged in |
| GET | `/uploads/{id}` | | uploader, and the two people in the order the photo belongs to |

## Notifications

| Method | Path | Body | Notes |
|---|---|---|---|
| GET | `/push/config` | | `{android, webKey}`: Android pushes are set up (FCM), and the Web Push (VAPID) public key for `pushManager.subscribe`. |
| PUT | `/push/device` | `{kind: "fcm", token}` or `{kind: "web", token: endpoint, p256dh, auth}` | This phone/browser wants pop-ups for the logged-in person. Web endpoints must be a known push service (Google, Mozilla, Apple, Microsoft). Max 5 devices per person. |
| DELETE | `/push/device` | `{token}` | Turn off on this device. Logging out removes the session's devices automatically. |

Notifications are sent for: every chat message (typed or automatic, through a database trigger), a new offer on
your request, being chosen, cooking steps, and admin announcements. Only devices whose login session is still
live get them. Tapping one opens `{type: "chat", post, with}`, `{type: "post", post}` or `{type: "news"}`.

## Admin (role admin; PIN-unlocked when a PIN is set)

| Method | Path | Body |
|---|---|---|
| GET | `/admin/pin` | |
| POST | `/admin/pin/unlock` | `{pin}` or `{recovery}` (recovery clears the PIN) |
| PUT / DELETE | `/admin/pin` | `{pin}` set (returns a one-time recovery code) / turn off |
| POST | `/admin/pin/lock` | |
| GET | `/admin/overview` | stats, last 500 posts, users, payments ledger |
| GET | `/admin/users/{id}` | one person's posts, deals, offers, earnings |
| POST | `/admin/posts/{id}` | `{action: hide\|unhide\|close\|cancel\|edit\|delete, title, details}` |
| POST | `/admin/users/{id}` | `{action: pause\|unpause\|dues_confirm\|make_admin\|remove_admin, amount}` |
| PUT | `/admin/config` | `{adminName, notice, fee, adminUpi}` |
| POST | `/admin/push` | `{title, body}`: an announcement pop-up to everyone with notifications on (6 per hour). Returns `{people}`. |

Every admin action is written to `audit_log`.
