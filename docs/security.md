# Security

## What the server enforces

- **Login:** phone OTP, 6 digits, HMAC-hashed with a secret pepper, 5-minute expiry, 5 tries, 30 s between codes, 5 codes per hour, per-IP limits.
- **Sessions:** 256-bit random tokens, only the SHA-256 hash is stored, 30-day expiry, HttpOnly + SameSite=Lax cookie (Secure in production). Logout deletes the session.
- **CSRF:** non-GET requests need `X-Requested-With: neighbor` and an allowed Origin.
- **Ownership on every write** (checked in Go, inside a transaction with row locks where it matters):
  - only the poster can choose a helper, close, reopen, mark done, rate, or edit delivery details;
  - only the chosen cook can post cooking steps, and steps only move forward;
  - only the payer can mark "paid", only the receiver can confirm; the **fee is computed by the server** from the admin's settings at confirmation (0% while the admin has no UPI ID);
  - chat threads are only between the poster and that one helper; the sender is always the logged-in user;
  - photos are served only to the uploader and the two people in that order.
- **Privacy:** home locations rounded to ~100 m; nearby posts are found by the server. Ordinary payers receive the payee's UPI; admin order/history responses disclose UPI only with the Owner contact capability. Staff customer profiles remain masked; the explicitly configured Owner can inspect full customer contacts. Finance has a separate audited payout ledger.
- **Validation:** every field is length-limited, control characters stripped, enums checked, coordinates range-checked, prices bounded; uploads are sniffed for the real image type.
- **Google sign-in:** the server checks Google's ID token itself (RS256 signature against Google's published keys, issuer, audience = our client ID, expiry, verified email). No Google secret or password is stored. An account can have a phone, Google, or both; a Google account can be linked to only one NeighborDoor account.
- **Login PIN:** Google or the phone code only gives a 10-minute login ticket; the session starts after the account PIN (4–8 digits, easy ones refused, stored as PBKDF2-SHA256). 5 wrong PINs lock PIN entry for 15 minutes; a ticket dies after 5 wrong tries. "Forgot PIN" sends a 6-digit code to the account email (45 s between codes, 5 tries, 10 minutes) and then asks for a new PIN; without email, the admin resets it.
- **Online payments (Razorpay):** amounts and the payee's linked account come from the server, never the phone. A payment counts only after the checkout's signature (HMAC with the key secret) or the webhook's signature (HMAC with the webhook secret) checks out, and the server re-reads the payment from Razorpay (order id and amount must match) and captures it. Recording is idempotent. The /pay page opens with a 30-minute signed link. PAN and bank details are sent straight to Razorpay; NeighborDoor stores only a masked line.
- **Push notifications:** a device is tied to the login session that registered it, so logging out or logging in
  elsewhere stops its pop-ups at once. Web Push payloads are encrypted for that one browser (RFC 8291, checked
  against the RFC's test vector) and signed with the server's own VAPID key; the server only posts to known
  browser push services (no redirects), so a made-up endpoint can't make it call anything else. The Firebase
  service-account key lives only in the hosting environment. Chat text shows on the lock screen, like any messenger.
- **One device at a time:** every login ends the account's other sessions in the database, and their live connections are closed at once with "logged out because your account was opened on another device".
- **Admin:** Owner identities are explicitly configured in `OWNER_PHONES` / `OWNER_EMAILS`; legacy `ADMIN_*` identities receive Operations access. Owner controls scoped staff assignments. Panel unlock is mandatory, with an optional separate panel PIN and recovery code, persistent attempt lockout and 15-minute idle expiry. Sensitive mutations and audit records commit atomically. Unrelated private-file access requires the Owner's active session/unlock and a successful audit write; ordinary participants retain their access. Private responses are not cached, and signed file links never transfer Owner authority.
- **Headers:** CSP, X-Frame-Options DENY, nosniff, strict referrer policy.
- **Rate limits:** per IP (120 burst, 600/min), per user (60 burst, 300/min), plus tighter limits on posting, offers, messages and uploads.

These checks are covered by `server/internal/app/app_test.go` (it tries the attacks and expects them to fail).

## Still to do before a large public launch

- **Cash and direct-UPI payments are not verified with a bank.** Two people can agree to call a payment "cash". Online payments through Razorpay Route are verified (signature + webhook); push people towards them once Route is live.
- **Rate limits are per instance** (in memory). With many instances, move them to Redis so the budget is shared.
- **Chats are private between the two people but not end-to-end encrypted;** admins with database access can read them. Say so in your privacy policy.
- **Files (photos, PDF bills, voice notes) live in PostgreSQL by default** (`UPLOAD_STORE=db`), so they survive redeploys and work with several servers. The type is checked from the bytes, each file is served only to the people allowed to see it (chat members, buyers who asked for a bill, everyone for listing photos), with a sandboxing CSP, and PDFs always download instead of opening as a page. Files that were uploaded but never attached are deleted after a day. When storage grows, move the files to S3 or R2 with presigned URLs.
- **MSG91 sending** follows their v5 OTP API but was not tested against a live account here; test with your DLT template before launch.
- Add a privacy policy and terms (DPDP Act 2023), and a way for users to delete their account.
