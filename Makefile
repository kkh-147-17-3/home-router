.PHONY: build build-web check deploy restart stop status dev-web dev-api

export PATH := /usr/local/go/bin:$(PATH)

build-web:
	cd web && npm ci && npm run build

build: build-web
	go build -o home-router .

dev-web:
	cd web && npm run dev

dev-api:
	go run .

check: build
	go vet ./...
	go test ./...
	./home-router -check -config config.example.yml

deploy: build
	sudo install -d -m 0700 /etc/home-router
	@if ! sudo test -f /etc/home-router/config.yml; then \
		sudo ./home-router -check -config config.yml && \
		sudo install -m 0600 config.yml /etc/home-router/config.yml; \
	fi
	sudo ./home-router -check -config /etc/home-router/config.yml
	@if ! systemctl cat home-router.service >/dev/null 2>&1; then \
		sudo install -m 0644 deploy/home-router.service /etc/systemd/system/home-router.service; \
	fi
	sudo systemctl daemon-reload
	sudo install -m 0755 home-router /usr/local/bin/home-router.new
	sudo mv /usr/local/bin/home-router.new /usr/local/bin/home-router
	sudo systemctl restart home-router

restart:
	sudo systemctl restart home-router

stop:
	sudo systemctl stop home-router

status:
	sudo systemctl status home-router
