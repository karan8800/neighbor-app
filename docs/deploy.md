# Deploying Neighbor

Two paths. Start with **A** (cheap, simple); move to **B** when you need more than one server.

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

## Checklist before real users

- [ ] `DEV_MODE=false`, real SMS working with your DLT template
- [ ] HTTPS only, `COOKIE_SECURE=true`
- [ ] Strong secrets, not in Git
- [ ] Admin: log in with your number, set PIN, save recovery code, add your UPI ID and commission
- [ ] Database backups tested by restoring once
- [ ] Load test run against this setup (`server/cmd/loadtest`)
- [ ] Privacy policy and terms published
