.PHONY: build web dev-api dev-web test e2e clean

# One binary with the dashboard and the browser client inside.
build: web
	go build -o bin/footfall .

web:
	cd client && npm install --no-audit --no-fund && npm run build
	cd web && npm install --no-audit --no-fund && npm run build
	cp client/dist/t.js client/dist/footfall.js web/dist/
	touch web/dist/.gitkeep

# Development: run these in two terminals, then open http://localhost:5174
dev-api:
	go run .

dev-web:
	cd web && npm run dev

# Needs an empty Postgres database: FOOTFALL_TEST_DATABASE_URL=postgres://… make test
test:
	go vet ./... && go test ./...

# Browser tests against the built binary; needs FOOTFALL_TEST_DATABASE_URL too.
e2e: build
	cd web && npx playwright install chromium && npx playwright test

clean:
	rm -rf bin client/dist web/dist/assets web/dist/*.html web/dist/*.js
