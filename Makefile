LIB = build/libbaudtone.so
ifeq ($(shell uname -s),Darwin)
LIB = build/libbaudtone.dylib
endif

.PHONY: all cli shared static check check-rust interop interop-dmodem clean
all: cli shared
cli:
	go build -o build/baudtone ./cmd/baudtone
shared:
	go build -buildmode=c-shared -o $(LIB) ./bindings/c
static:
	go build -buildmode=c-archive -o build/libbaudtone.a ./bindings/c
check: shared
	go test -race ./...
	$(CC) -std=c11 -Wall -Werror -Iinclude examples/c/loopback.c -Lbuild -lbaudtone -Wl,-rpath,$(CURDIR)/build -o build/check-c
	./build/check-c
	$(CXX) -std=c++14 -Wall -Werror -Iinclude examples/cpp/loopback.cpp -Lbuild -lbaudtone -Wl,-rpath,$(CURDIR)/build -o build/check-cpp
	./build/check-cpp
	PYTHONPATH=bindings/python python3 -m unittest discover -s bindings/python
check-rust:
	cargo test --manifest-path bindings/rust/Cargo.toml
	cargo run --manifest-path bindings/rust/Cargo.toml --example loopback
interop: shared
	PYTHONPATH=bindings/python python3 tests/spandsp.py
	go test -tags interop -count=1 ./v42bis ./fax ./tests
interop-dmodem:
	go test -tags dmodem -count=1 -v ./tests

clean:
	$(RM) build/baudtone build/check-c build/check-cpp
	$(RM) build/libbaudtone.a build/libbaudtone.h build/libbaudtone.so build/libbaudtone.dylib
	$(RM) -r bindings/python/__pycache__ tests/__pycache__ bindings/rust/target
