.PHONY: run test e2e build web load

# Local development (needs DATABASE_URL pointing at a PostGIS database)
run:
	cd server && DEV_MODE=true DEV_SHOW_ADMIN_OTP=true COOKIE_SECURE=false WEB_DIR=../web OTP_PEPPER=$${OTP_PEPPER:-dev-pepper-change-me-123456} go run ./cmd/api

test:
	cd server && go vet ./... && go test ./... -count=1

e2e:
	python3 tools/e2e.py

build:
	docker build -f server/Dockerfile -t neighbor-api .

load:
	cd server && go run ./cmd/loadtest -db "$$DATABASE_URL" -url http://localhost:8080 -users 3000 -posts 2000 -c 50 -d 30s
