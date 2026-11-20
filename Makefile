.PHONY: build run test fmt fuzz bench

build:
	go build -o bin/keg .

run:
	go run .

test:
	go test -v ./...

fuzz:
	go test ./internal/codec/ -fuzz=FuzzDataRecord -fuzztime=15s
	go test ./internal/codec/ -fuzz=FuzzHintRecord -fuzztime=15s

bench:
	go test ./internal/codec/ -run=NONE -bench=. -benchmem

fmt:
	gofmt -s -w .

clean: 
	rm -rf bin/