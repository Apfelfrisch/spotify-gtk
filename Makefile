BIN := bin/spotify
PKG := ./cmd/spotify

.PHONY: build run vet tidy deps clean install uninstall

## build: native binary
build:
	go build -o $(BIN) $(PKG)

run: build
	./$(BIN)

vet:
	go vet ./...

tidy:
	go mod tidy

## deps: Debian/Ubuntu build dependencies
deps:
	sudo apt-get install -y gcc pkg-config \
		libogg-dev libvorbis-dev libflac-dev libmpg123-dev libasound2-dev \
		libgtk-4-1 libadwaita-1-0

PREFIX ?= $(HOME)/.local

## install: build, then install the binary, icon and desktop entry (user-local)
install: build
	install -Dm755 $(BIN) $(PREFIX)/bin/spotify-go
	install -Dm644 assets/spotify-go.png $(PREFIX)/share/icons/hicolor/256x256/apps/spotify-go.png
	install -Dm644 packaging/spotify-go.desktop $(PREFIX)/share/applications/spotify-go.desktop
	-update-desktop-database $(PREFIX)/share/applications 2>/dev/null || true
	-gtk-update-icon-cache -f -t $(PREFIX)/share/icons/hicolor 2>/dev/null || true
	@echo "Installed. spotify-go should appear in the app menu; run 'spotify-go' if ~/.local/bin is on PATH."

## uninstall: remove the installed files
uninstall:
	rm -f $(PREFIX)/bin/spotify-go
	rm -f $(PREFIX)/share/icons/hicolor/256x256/apps/spotify-go.png
	rm -f $(PREFIX)/share/applications/spotify-go.desktop
	-update-desktop-database $(PREFIX)/share/applications 2>/dev/null || true

clean:
	rm -rf bin
