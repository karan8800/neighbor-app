.PHONY: run test test-server test-web test-mobile check e2e build web load

# Tests DROP/CREATE the public schema: use a dedicated disposable database only.
TEST_REPORT ?= .test-results/go-tests.json

# Local development (needs DATABASE_URL pointing at a PostGIS database)
run:
	cd server && DEV_MODE=true DEV_SHOW_ADMIN_OTP=true COOKIE_SECURE=false WEB_DIR=../web OTP_PEPPER=$${OTP_PEPPER:-dev-pepper-change-me-123456} go run ./cmd/api

test: test-server

test-server:
	@test -n "$$TEST_DATABASE_URL" || { echo 'TEST_DATABASE_URL is required (disposable PostGIS database only).'; exit 1; }
	@mkdir -p "$$(dirname "$(TEST_REPORT)")"
	cd server && go vet -mod=readonly ./...
	(cd server && go test -mod=readonly -race -timeout 18m -json ./... -count=1) > "$(TEST_REPORT)"
	python3 tools/check_release.py go-report "$(TEST_REPORT)"

test-web:
	python3 tools/check_release.py static
	python3 -m unittest discover -s tools -p 'test_*.py' -v

test-mobile:
	cd mobile && flutter pub get --enforce-lockfile && flutter analyze --fatal-infos --fatal-warnings && flutter test --concurrency=1

check: test-server test-web test-mobile

e2e:
	python3 tools/e2e.py

build:
	docker build -f server/Dockerfile -t neighbor-api .

load:
	cd server && go run ./cmd/loadtest -db "$$DATABASE_URL" -url http://localhost:8080 -users 3000 -posts 2000 -c 50 -d 30s
