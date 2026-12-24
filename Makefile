.PHONY: build build-arm64 run test race lint fmt docker clean

build:
	go build -trimpath -ldflags="-s -w" -o bin/ondatv ./cmd/ondatv

build-arm64:
	GOOS=linux GOARCH=arm64 CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/ondatv-linux-arm64 ./cmd/ondatv

run:
	IPTV_DATA_DIR=./data IPTV_LOG_LEVEL=debug go run ./cmd/ondatv

test:
	go test ./...

race:
	go test -race ./...

lint:
	go vet ./...
	golangci-lint run

fmt:
	gofmt -w .

docker:
	docker compose up -d --build

clean:
	rm -rf bin data
