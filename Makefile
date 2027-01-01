.PHONY: web server server-linux build run lint tidy clean

web:
	cd web && npm install && npm run build

server:
	go build -o mingyu-server .

server-linux:
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags nodynamic -trimpath -ldflags="-s -w" -o mingyu-server .

build: web server

run: build
	./mingyu-server -config config.dev.toml

lint:
	go vet ./...
	gofmt -l .

tidy:
	go mod tidy

clean:
	rm -f mingyu-server
	rm -rf data

.PHONY: docs docs-check

docs:
	go run ./cmd/apidoc-gen

docs-check:
	go run ./cmd/apidoc-gen -check
