.PHONY: build run test test-v fmt fuzz bench clean

BENCH_PKG ?= ./...
BENCH_FILTER ?= .
BENCHTIME ?= 10x
BENCH_COUNT ?= 1

build:
	go build -o bin/keg .

run:
	go run .

test:
	go test ./...

test-v:
	go test -v ./...

fuzz:
	go test ./internal/codec/ -fuzz=FuzzDataRecord -fuzztime=15s
	go test ./internal/codec/ -fuzz=FuzzHintRecord -fuzztime=15s

bench:
	go test $(BENCH_PKG) -run '^$$' -bench '$(BENCH_FILTER)' -benchmem -benchtime=$(BENCHTIME) -count=$(BENCH_COUNT)

fmt:
	gofmt -s -w .

clean:
	rm -rf bin/
