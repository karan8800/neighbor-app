# Deploying NeighborDoor

Start with **0** to show friends today, **A** for a real always-on server, **B** when you need more than one server.

---

## 0. Share from your own computer, free, in 5 minutes (Cloudflare Quick Tunnel)

Good for a small test group. Your computer must stay on with Docker running.

1. Install once (PowerShell): `winget install --id Cloudflare.cloudflared`, then reopen the terminal.
2. With the app running (`docker compose up -d`), run:
   ```powershell
   cloudflared tunnel --url http://localhost:8080
   ```
3. It prints a link like `https://random-words.trycloudflare.com`. Share that. It changes every time you restart the command.
4. In `.env` keep `DEV_SHOW_ADMIN_OTP=false`. Testers see their own code on screen; your admin code appears only in
   `docker compose logs api` (look for `DEV OTP`). Anyone with the link can still log in as any *non-admin* number,
   so share it only with people you trust until real SMS is set up.

Limits: no uptime guarantee, about 200 requests at the same moment, link changes on restart.

## Free hosted link from GitHub: Render (app) + Neon (database)

No server to manage; you get a fixed link like `https://neighbor-app.onrender.com`.

1. **Neon** (neon.com): sign up with GitHub, create a project (region: Singapore or Mumbai if offered).
   Copy the connection string. It looks like `postgresql://...neon.tech/neondb?sslmode=require...`.
   The server removes `channel_binding` and switches `-pooler` hosts to direct automatically.
2. **Render** (render.com): sign up with GitHub and allow access to the `neighbor-app` repo.
   New → Web Service → pick the repo → Language **Docker**, Instance type **Free**.
   Advanced: Dockerfile Path `./server/Dockerfile`, Docker Build Context Directory `.`, Health Check Path `/healthz`.
3. Environment variables: `DATABASE_URL` (from Neon), `OTP_PEPPER` (40+ random characters),
   `ADMIN_PHONES=+91...`, `DEV_MODE=true`, `SMS_PROVIDER=console`, `COOKIE_SECURE=true`, `TRUST_PROXY=true`,
   `DB_MAX_CONNS=5`. For Google sign-in add `GOOGLE_CLIENT_ID` (and optionally `ADMIN_EMAILS`), see below.
4. Create. The first build takes a few minutes; then open the `onrender.com` link.

Free-tier limits: the app sleeps after 15 minutes without visitors and takes about a minute to wake;
files are kept in the database (`UPLOAD_STORE=db`), so they survive restarts, but they count towards Neon free's 1 GB storage
and limited compute hours. Fine for testing with friends, not for a real launch.

## Free always-on server options

- **Oracle Cloud Always Free:** an ARM VM (2 OCPU / 12 GB since June 2026) is free with no time limit. Pick the
  Mumbai or Hyderabad region and Ubuntu 24.04 (ARM); the Docker image builds for ARM automatically. Card needed for
  sign-up; free capacity is sometimes unavailable, so retry later if creation fails. Then follow **A** below.
- **AWS Free plan:** new accounts get up to $200 credit for 6 months; the account closes when it ends unless you
  upgrade. Use a small EC2 (for example t4g.small) or Lightsail in ap-south-1 and follow **A**.
- **No domain?** Use `<server-ip-with-dashes>.sslip.io` (for example `13-233-10-5.sslip.io`) as the Caddy site
  name; it points to your IP and Caddy still gets a free HTTPS certificate.

---

## A. One server with Docker Compose (Lightsail, EC2 or any VPS)

Cost: about ₹1,000–2,000 per month for a 2 vCPU / 4 GB machine.

1. **Create the server:** Ubuntu 24.04, 2 vCPU / 4 GB. Open ports 22, 80, 443 only.
2. **Install Docker:**
   ```bash
   curl -fsSL https://get.docker.com | sh
   sudo usermod -aG docker $USER   # log out and back in
   ```
3. **Get the code** (from your private GitHub repo):
   ```bash
   git clone https://github.com/<you>/neighbor-app.git && cd neighbor-app
   cp .env.example .env
   nano .env   # set POSTGRES_PASSWORD, OTP_PEPPER (openssl rand -hex 32), ADMIN_PHONES
   ```
   For a first private test keep `DEV_MODE=true` (OTP shows on screen). For real users set
   `DEV_MODE=false`, `SMS_PROVIDER=msg91` and your MSG91 keys.
4. **HTTPS with Caddy** (free certificates). Point your domain's A record to the server, then create `Caddyfile`:
   ```
   neighbor.yourdomain.in {
     reverse_proxy api:8080
   }
   ```
   and add to `docker-compose.yml`:
   ```yaml
     caddy:
       image: caddy:2
       ports: ["80:80", "443:443"]
       volumes: ["./Caddyfile:/etc/caddy/Caddyfile", "caddy:/data"]
       depends_on: [api]
       restart: unless-stopped
   ```
   (add `caddy:` under `volumes:` at the bottom, and remove the `ports:` line from `api` so it's only reachable through Caddy).
   In `.env` set `COOKIE_SECURE=true` and `TRUST_PROXY=true`.
5. **Start:** `docker compose up -d --build`, then open `https://neighbor.yourdomain.in`.
6. **Backups:** daily database dump to S3:
   ```bash
   docker compose exec -T db pg_dump -U neighbor neighbor | gzip > backup-$(date +%F).sql.gz
   ```
7. **Updates:** `git pull && docker compose up -d --build` (migrations run automatically).

---

## B. AWS with ECS Fargate + RDS (autoscaling)

Cost: roughly ₹6,000–12,000 per month to start (RDS + 2 Fargate tasks + ALB).

1. **RDS PostgreSQL 16** (db.t4g.medium, Multi-AZ when you can afford it, automated backups on).
   Connect once and run `CREATE EXTENSION postgis;`.
2. **Secrets Manager:** store `DATABASE_URL` (with `sslmode=require`), `OTP_PEPPER`, `MSG91_AUTH_KEY`.
3. **ECR:** create a repository `neighbor-api`, then from the repo root:
   ```bash
   aws ecr get-login-password | docker login --username AWS --password-stdin <acct>.dkr.ecr.ap-south-1.amazonaws.com
   docker build -f server/Dockerfile -t neighbor-api .
   docker tag neighbor-api <acct>.dkr.ecr.ap-south-1.amazonaws.com/neighbor-api:v1
   docker push <acct>.dkr.ecr.ap-south-1.amazonaws.com/neighbor-api:v1
   ```
4. **EFS** file system for photos, mounted in the task at `/app/uploads` (so every task sees the same files).
5. **ECS cluster (Fargate)** in region `ap-south-1` (Mumbai). Task: 0.5 vCPU / 1 GB, port 8080,
   env `DEV_MODE=false SMS_PROVIDER=msg91 COOKIE_SECURE=true TRUST_PROXY=true DB_MAX_CONNS=15 ADMIN_PHONES=...`,
   secrets from step 2, health check `/healthz`.
6. **ALB** with an HTTPS listener (certificate from ACM) forwarding to the service. Set the target
   group's idle timeout to 120 s so WebSockets stay open.
7. **Service autoscaling:** min 2 tasks, max 10, target CPU 60%.
8. **Domain:** Route 53 (or your DNS) alias to the ALB.

Keep `DB_MAX_CONNS × max tasks` below the RDS connection limit (about 400 on db.t4g.medium), or put
RDS Proxy in front.

---

## Maps and place names

- Place search and "what is this address" go through the server to Photon (OpenStreetMap data),
  setting `GEO_URL` (default `https://photon.komoot.io`). Results are cached for days, and each
  user and the whole server have a request budget, so the free public service is used politely.
- Maps in the browser use OpenStreetMap tiles with attribution. That's fine while traffic is
  small. When you grow, switch the tile URL in `web/index.html` (`osmTiles`) to a provider such as
  MapTiler or Stadia (free tiers with a key) and add its domain to the CSP `img-src` in `app.go`.

## Checklist before real users

- [ ] `DEV_MODE=false`, real SMS working with your DLT template
- [ ] HTTPS only, `COOKIE_SECURE=true`
- [ ] Strong secrets, not in Git
- [ ] Admin: log in with your number, set PIN, save recovery code, add your UPI ID and commission
- [ ] Database backups tested by restoring once
- [ ] Load test run against this setup (`server/cmd/loadtest`)
- [ ] Privacy policy and terms published

## Sign in with Google

1. console.cloud.google.com → create a project (e.g. "Neighbor").
2. APIs & Services → OAuth consent screen → External → app name, support email, your email as developer contact → Save.
   Scopes: only the default `email`, `profile`, `openid`. Publish the app (no verification needed for these scopes).
3. Credentials → Create credentials → OAuth client ID → **Web application**.
   Authorized JavaScript origins: `https://neighbor-app.onrender.com` (and `http://localhost:8080` for local testing).
   No redirect URI is needed.
   On **Branding**: Application home page `https://neighbor-app.onrender.com`, Privacy policy `https://neighbor-app.onrender.com/privacy`, Terms `https://neighbor-app.onrender.com/terms`. Then Audience → Publish app.
4. Copy the Client ID (ends with `.apps.googleusercontent.com`) into Render env `GOOGLE_CLIENT_ID`. There is no secret to store.

One account is logged in on one device at a time: a new login (phone OTP or Google) logs out every other device right away.

## Login PIN and "Forgot PIN" emails

Every login has two steps: Google (or a phone code), then the account PIN. New accounts create the PIN at
their first login; people who were already logged in create it at their next login (or from the account menu).
5 wrong PINs lock PIN entry for 15 minutes. The admin can reset someone's PIN (admin → user → Reset login PIN).

"Forgot PIN" sends a 6-digit code to the account's email. To turn it on with Resend (free: 3,000 emails a month):
1. resend.com → sign up → Domains → Add domain (your own domain) → add the DNS records it shows at your domain
   registrar → wait until it says Verified.
2. API Keys → Create API key (permission: Sending access). Copy it once; never share it.
3. Render env: `EMAIL_PROVIDER=resend`, `EMAIL_API_KEY=<the key>`, `EMAIL_FROM=NeighborDoor <login@yourdomain.in>`.
Brevo works the same way (`EMAIL_PROVIDER=brevo`, key from SMTP & API → API keys, a verified sender).

## Online payments (Razorpay Route)

1. Razorpay Dashboard → **Route** → enable it (or ask Razorpay support to enable Route on your account).
2. Account & Settings → **API Keys** → Generate Live key. Put `RAZORPAY_KEY_ID` and `RAZORPAY_KEY_SECRET`
   in Render's Environment. Never paste the secret anywhere else.
3. Account & Settings → **Webhooks** → Add: URL `https://neighbor-app.onrender.com/hooks/razorpay`, events
   `payment.captured` and `order.paid`, a secret of your choice → put the same secret in `RAZORPAY_WEBHOOK_SECRET`.
4. People who receive money open the account menu → **Get paid online** and add their name (as on PAN), PAN and a
   UPI ID or bank account. Razorpay creates a linked account for them.
5. Payers then see **Pay online** on the deal. The price minus the commission (admin panel → commission %) goes
   to the receiver's linked account; the commission stays in your Razorpay balance. Razorpay's own fee (about 2%
   + GST) is taken from your share, so keep the commission at 3% or more.

## Push notifications

**Website:** nothing to set up. People turn them on from the account menu → Notifications (Chrome, Edge, Firefox,
Samsung Internet; Safari on iPhone only when the site is added to the Home Screen). The server creates its Web Push
keys by itself on first use.

**Android app (Firebase Cloud Messaging), one time:**
1. console.firebase.google.com → **Create a project** → choose your existing Google Cloud project **Neighbor**
   (so it's the same project as Google sign-in) → Google Analytics off → Create.
2. Project overview → **Add app** → Android → package name `com.aitainment.neighbor`, nickname `NeighborDoor` →
   Register app → **Download google-services.json** → skip the remaining SDK steps (Next, Next, Continue to console).
3. Put the file at `mobile/firebase/google-services.json`, commit and push. GitHub Actions builds an APK with
   notifications (version 1.2.0 or newer).
4. Firebase → ⚙️ **Project settings** → **Service accounts** → **Generate new private key** → Generate key. A JSON
   file downloads. **It is a secret.**
5. Render → your service → **Environment** → Add environment variable: key `FCM_SERVICE_ACCOUNT`, value = the whole
   text of that JSON file (open it in Notepad, Ctrl+A, Ctrl+C, paste) → Save, rebuild and deploy. Then delete the
   downloaded key file (or keep it only in a password manager).
6. Install the new APK, log in, allow notifications when Android asks.

If the Render log shows `fcm: 403 … SERVICE_DISABLED`, open Google Cloud console → APIs & Services → Library →
**Firebase Cloud Messaging API** → Enable.
