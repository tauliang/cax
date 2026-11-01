.PHONY: build generate test coverage web-test e2e audit dev

build:
	go build ./cmd/...
	npm --prefix web run build
	npm --prefix agency-web run build

generate:
	go tool oapi-codegen -generate types,skip-prune -package federation -o internal/federation/events_generated.go api/events.yaml
	go tool oapi-codegen -generate types -package contracts -o internal/contracts/generated.go api/public.yaml
	go tool oapi-codegen -generate types,skip-prune -package federation -o internal/federation/generated.go api/internal.yaml
	npm --prefix web run generate
	npm --prefix web run generate:internal
	go tool oapi-codegen -generate types -package reviewer -o internal/reviewer/generated.go api/reviewer.yaml
	npm --prefix agency-web run generate

test:
	go test -race ./...
	npm --prefix web test
	npm --prefix agency-web test

coverage:
	mkdir -p coverage
	go test -race -coverprofile=coverage/go.out ./...
	go tool cover -func=coverage/go.out | tee coverage/go-summary.txt
	python3 scripts/check-coverage.py coverage/go.out
	npm --prefix web run test:coverage
	npm --prefix agency-web run test:coverage

e2e:
	npm --prefix web run test:e2e

audit:
	go mod verify
	go vet ./...
	npm --prefix web audit --audit-level=low
	go run golang.org/x/vuln/cmd/govulncheck@v1.1.4 ./...
	go run github.com/zricethezav/gitleaks/v8@v8.30.1 dir --redact --no-banner .

dev:
	bash scripts/dev.sh
