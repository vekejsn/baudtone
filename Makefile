LIB = build/libbaudtone.so
ifeq ($(shell uname -s),Darwin)
LIB = build/libbaudtone.dylib
endif

.PHONY: all cli docs docs-tools docs-api docs-all shared static check check-rust check-pbx interop interop-dmodem scenarios soak soak-dmodem endurance candidate clean
all: cli shared
cli:
	go build -o build/baudtone ./cmd/baudtone
docs-tools:
	sh docs/api/install-tools.sh
docs docs-api docs-all: export PATH := $(CURDIR)/build/doc-tools/bin:$(PATH)
docs:
	mkdir -p build
	cd docs && pandoc --from=gfm --to=html5 --file-scope --section-divs \
		--toc --toc-depth=1 --embed-resources --template=manual.html --lua-filter=manual.lua \
		README.md getting-started.md cli.md raspberry-pi.md hayes.md sip.md bbs.md \
		modem.md go.md c.md cpp.md python.md rust.md fax.md fax-api.md \
		performance.md verification.md -o ../build/baudtone.html
docs-all: docs
docs-api docs-all: shared
	$(RM) -r build/docs
	mkdir -p build/docs/go
	cp docs/baudtone.svg docs/api/style.css build/docs/
	# In the combined site, use the matching local API pages even when offline.
	if [ "$@" = docs-all ]; then \
		mkdir -p build/docs/manual && \
		sed 's|href="https://vekejsn\.github\.io/baudtone/|href="../|g' build/baudtone.html > build/docs/manual/index.html; \
	fi
	go run ./docs/api
	API=c HEADER=include/baudtone.h doxygen docs/api/Doxyfile
	API=cpp HEADER=include/baudtone.hpp doxygen docs/api/Doxyfile
	BAUDTONE_LIB="$(CURDIR)/$(LIB)" python3 -m pdoc --no-show-source -t docs/api -o build/docs/python bindings/python/baudtone.py
	cargo doc --locked --no-deps --manifest-path bindings/rust/Cargo.toml --target-dir build/doc-rust
	mv build/doc-rust/doc build/docs/rust
	python3 docs/api/check.py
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
check-pbx:
	sh tests/pbx/run.sh
scenarios:
	go test -tags scenarios -count=1 -run Scenarios -v ./tests ./sip

endurance:
	go test -tags 'soak endurance' -timeout 1h -count=1 -run Endurance -v ./tests
interop: shared
	PYTHONPATH=bindings/python python3 tests/spandsp.py
	go test -tags interop -count=1 ./v42bis ./fax ./tests
interop-dmodem:
	go test -tags dmodem -count=1 -v ./tests
soak: cli
	build/baudtone benchmark --standard v32bis --codec g726-40 --bytes 1048576
	build/baudtone benchmark --standard v32bis --codec g722-64 --bytes 1048576
	build/baudtone benchmark --standard v32bis-9600 --codec g726-32 --bytes 1048576
	build/baudtone benchmark --standard v32bis --link v42bis --codec pcmu --snr 32 --shift 1 --drift 40 --delay 17ms --echo 0.35 --echo-delay 20ms --bytes 1048576
	build/baudtone benchmark --standard v22bis --link v42bis --codec pcma --snr 14 --shift 2 --drift 80 --delay 30ms --bytes 1048576
	go test -tags soak -count=1 -run Soak -v ./tests
	go test -tags soak -count=1 -run TestMediaLifecycle ./sip
soak-dmodem:
	go test -tags 'dmodem soak' -count=1 -run DModemSoak -v ./tests

RC = baudtone-0.1.0-rc.1
candidate: cli shared static
	test "$$(go env GOOS)/$$(go env GOARCH)" = linux/amd64
	mkdir -p build/rc
	tar -czf build/rc/$(RC)-linux-amd64.tar.gz --transform='s,^,$(RC)-linux-amd64/,' \
		LICENSE build/baudtone build/libbaudtone.so build/libbaudtone.a \
		include/baudtone.h include/baudtone.hpp bindings/python/baudtone.py \
		bindings/rust/Cargo.toml bindings/rust/Cargo.lock bindings/rust/build.rs bindings/rust/src
	CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -o build/rc/$(RC)-windows-amd64.exe ./cmd/baudtone
	CGO_ENABLED=0 GOOS=darwin GOARCH=amd64 go build -trimpath -o build/rc/$(RC)-darwin-amd64 ./cmd/baudtone
	CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -o build/rc/$(RC)-darwin-arm64 ./cmd/baudtone
	cd build/rc && sha256sum $(RC)-* > SHA256SUMS

clean:
	$(RM) -r build/docs build/doc-rust build/doc-tools
	$(RM) build/baudtone build/baudtone.html build/check-c build/check-cpp
	$(RM) build/libbaudtone.a build/libbaudtone.h build/libbaudtone.so build/libbaudtone.dylib
	$(RM) -r bindings/python/__pycache__ tests/__pycache__ bindings/rust/target build/rc
