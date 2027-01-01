MODULE := github.com/sealbro/go-discord-caller

# Packages included in coverage: everything except cmd/ and integration/.
COVER_PKGS := $(shell go list ./... | grep -v -E '^$(MODULE)/(cmd|integration)(/|$$)' | grep -v '$(MODULE)/internal/telemetry' | grep -v '$(MODULE)/internal/gatewaytest')
COVER_PKGS_CSV := $(shell echo $(COVER_PKGS) | tr ' ' ',')

STRESS_DURATION ?=
export STRESS_DURATION
STRESS_CYCLES ?=
export STRESS_CYCLES
STRESS_TIMEOUT := $(if $(STRESS_DURATION),$(STRESS_DURATION)10m,60m)
STRESS_FLAGS := --tags=stress -v -count=1 -timeout $(STRESS_TIMEOUT) ./integration/

.PHONY: test test-unit test-integration coverage clean-cache \
	test-stress test-stress-audio test-stress-star test-stress-mixminus test-stress-start-cancel \
	test-quality test-quality-baseline install-visqol bench-opus sec release generate-api

# generate-api regenerates the gRPC code of the store and control contracts.
# release tags api/v<version> too when api/ changed since the last api tag.
generate-api:
	cd api && buf lint && buf generate && go mod tidy

clean-cache:
	go clean -testcache

GO_VERSION := $(shell grep -m1 '^go ' go.mod | awk '{print $$2}' | cut -d. -f1,2)

# The scan runs in the Dockerfile's sec stage, the same one CI builds: gosec
# cannot type-check the libopus and libdave packages without that toolchain.
sec:
	docker build --target sec --build-arg GO_VERSION=$(GO_VERSION) .

RELEASE_VERSION := $(shell grep -m1 -oE '^\#\# \[[0-9]+\.[0-9]+\.[0-9]+\]' CHANGELOG.md | grep -oE '[0-9]+\.[0-9]+\.[0-9]+')

release:
	@if [ -z "$(RELEASE_VERSION)" ]; then \
		echo "Could not find a version heading in CHANGELOG.md"; exit 1; \
	fi
	@if git rev-parse "$(RELEASE_VERSION)" >/dev/null 2>&1; then \
		echo "Tag $(RELEASE_VERSION) already exists"; exit 1; \
	fi
	@tags="$(RELEASE_VERSION)"; \
	last=$$(git tag --list 'api/v*' --sort=-v:refname | head -1); \
	if [ -z "$$last" ] || ! git diff --quiet "$$last" HEAD -- api; then \
		tags="$$tags api/v$(RELEASE_VERSION)"; \
		if [ -z "$$last" ]; then why="has no tag yet"; else why="changed since $$last"; fi; \
		echo "api/ $$why: also tagging api/v$(RELEASE_VERSION)"; \
	else \
		echo "api/ unchanged since $$last: no api tag"; \
	fi; \
	read -p "Do you want to make this $(RELEASE_VERSION) release? [y/N] " ans; \
	case "$$ans" in \
		[yY]) ;; \
		*) echo "Aborted"; exit 1;; \
	esac; \
	for t in $$tags; do git tag "$$t" || exit 1; done; \
	git push origin $$tags

test-unit:
	go test --race -covermode=atomic -coverprofile=unit.out \
		-coverpkg=$(COVER_PKGS_CSV) \
		./internal/...

test-integration:
	go test --tags=integration --timeout=15m -covermode=atomic -coverprofile=coverage.out \
		-coverpkg=$(COVER_PKGS_CSV) \
		./integration/...

test-stress-audio:
	go test $(STRESS_FLAGS) -run TestStress_AllBotsPlayAudio

test-stress-star:
	go test $(STRESS_FLAGS) -run TestStress_OneManyStarTopologyLong

test-stress-mixminus:
	go test $(STRESS_FLAGS) -run TestStress_GuildCallerMixMinusLong

test-stress-start-cancel:
	go test $(STRESS_FLAGS) -run TestStress_StartCancelStart

test-stress:
	go test $(STRESS_FLAGS)

# Voice quality matrix: mono/stereo x bitrate x callers x mix/relay x FEC,
# scored against the unencoded ideal mix. Writes WAVs and report.md to
# QUALITY_OUT and fails on a drop below internal/opus/testdata/quality_baseline.json.
# Adds ViSQOL MOS scores when visqol-jax is installed: run `make install-visqol`
# once, or point VISQOL at another ViSQOL v3 binary.
QUALITY_OUT ?= $(CURDIR)/quality-out
export QUALITY_OUT
VISQOL_DIR ?= $(HOME)/src/visqol
VISQOL ?= $(wildcard $(VISQOL_DIR)/.venv/bin/visqol-jax)
export VISQOL
QUALITY_FLAGS := --tags=quality -run TestQualityMatrix -count=1 -v -timeout 30m ./internal/opus/

test-quality:
	go test $(QUALITY_FLAGS)

test-quality-baseline:
	QUALITY_UPDATE_BASELINE=1 go test $(QUALITY_FLAGS)

# Encode and decode CPU per 20 ms frame for each encoder setting the quality
# matrix scores, with the share of hybrid-mode packets. Compare runs with
# benchstat: BENCH_COUNT=10 make bench-opus > new.txt
BENCH_COUNT ?= 1
bench-opus:
	go test -run '^$$' -bench 'MixerEncode|ListenerDecode' -benchtime 2s -count $(BENCH_COUNT) ./internal/opus/

# visqol-jax is ViSQOL in pure Python and JAX: no Bazel, Xcode or C++ build,
# which the C++ ViSQOL needs and which fails with current macOS toolchains.
install-visqol:
	test -d $(VISQOL_DIR) || git clone https://github.com/google/visqol $(VISQOL_DIR)
	test -x $(VISQOL_DIR)/.venv/bin/python || python3 -m venv $(VISQOL_DIR)/.venv
	$(VISQOL_DIR)/.venv/bin/pip install --quiet $(VISQOL_DIR)/jax

test:
	@start=$$(date +%s); \
	$(MAKE) --no-print-directory -j2 test-unit test-integration && \
	echo "mode: atomic" > combined.out && \
	grep -h -v "^mode:" unit.out coverage.out >> combined.out && \
	go tool cover -func=combined.out; \
	status=$$?; \
	elapsed=$$(( $$(date +%s) - start )); \
	printf 'make test: total %dm%02ds\n' $$((elapsed / 60)) $$((elapsed % 60)); \
	exit $$status
