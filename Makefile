BINARY_MAC = dist/mac_browser
BINARY_WIN = dist/win_browser.exe

build-mac:
	GOOS=darwin GOARCH=arm64 go build -o $(BINARY_MAC) ./collector

build-windows:
	GOOS=windows GOARCH=amd64 go build -o $(BINARY_WIN) ./collector

build-all: build-mac build-windows

clean:
	rm -rf dist/
