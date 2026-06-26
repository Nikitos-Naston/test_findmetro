.PHONY: run  build docker-up docker-down 

run:
	go run ./cmd/server


build:
	mkdir -p bin
	go build -o bin/metrofind ./cmd/server

docker-up:
	docker compose up --build

docker-down:
	docker compose down -v


