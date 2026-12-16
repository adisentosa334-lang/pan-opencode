.PHONY: test build linux-arm64 linux-amd64 windows dist

test:
	go test ./...

build:
	go build -o pan-opencode .

linux-arm64:
	GOOS=linux GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o pan-opencode-linux-arm64 .

linux-amd64:
	GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o pan-opencode-linux-amd64 .

windows:
	GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o pan-opencode.exe .
