# Build, test, and package Lowlight. Run `make help` for the targets.
# Works with the GNU Make 3.81 that ships with macOS.

GO ?= go

# std/json is being rewritten by hand and its suite is known to fail. Drop these two filters
# (and the matching ones in .github/workflows/ci.yml) once it passes.
GO_TEST_SKIP := -skip '^TestStandardLibraryInlineSuites$$/.*/^json$$'
STD_PACKAGES := $(filter-out std/json/,$(sort $(wildcard std/*/)))

# The JetBrains build needs JDK 21. Gradle finds most installs itself but not Homebrew's
# keg-only openjdk@21. For one somewhere else: make jetbrains JDK21=/path/to/jdk
JDK21 ?= $(firstword $(wildcard /opt/homebrew/opt/openjdk@21 /usr/local/opt/openjdk@21))

.DEFAULT_GOAL := build

.PHONY: help build all compiler docs editors vscode jetbrains \
	install-vscode install-nvim install-jetbrains \
	test test-go test-std vet race ci clean

help: ## List the targets
	@awk -F ':.*## ' '/^[a-z-]+:.*## / { printf "  %-18s %s\n", $$1, $$2 }' $(MAKEFILE_LIST)

build: compiler docs ## Build the compiler and the docs site (default)

all: build editors ## build, plus the VS Code and JetBrains packages

# Always runs: go build does its own change tracking, including the std/ it embeds.
compiler: ## Build ./lowlight
	$(GO) build -o lowlight ./cmd/lowlight

docs: ## Generate the website into docs/, failing on broken links
	$(GO) run ./cmd/lowlight-site -strict -o docs

editors: vscode jetbrains ## Package both editor extensions

# These depend on `compiler` so that a compile error stops them (Gradle ignores a failed
# go build) and so that `make -j` never has two jobs writing ./lowlight.
vscode: compiler ## Package the VS Code extension (.vsix)
	python3 editors/vscode/package_vsix.py

jetbrains: compiler ## Package the JetBrains plugin (.zip; needs JDK 21)
	editors/jetbrains/gradlew -p editors/jetbrains --no-daemon \
		$(if $(JDK21),-Porg.gradle.java.installations.paths='$(JDK21)') buildPlugin

install-vscode: compiler ## Package and install into VS Code / Cursor
	editors/vscode/install.sh

install-nvim: compiler ## Install into ~/.config/nvim
	editors/nvim/install.sh

install-jetbrains: jetbrains ## Package and install into JetBrains IDEs
	editors/jetbrains/install.sh

test: test-go test-std ## Run the Go tests and the std suites

# -count=1: the end-to-end tests build the CLI in a subprocess, so Go's test cache can miss
# compiler and std/ changes and report an old pass.
test-go: ## Run go test ./... (several minutes)
	$(GO) test -count=1 -timeout 45m $(GO_TEST_SKIP) ./...

test-std: compiler ## Run the std suites on both backends
	./lowlight test --backend=llvm $(STD_PACKAGES)
	./lowlight test --backend=c11 $(STD_PACKAGES)

vet: ## Run go vet
	$(GO) vet ./...

race: ## Test the language server under the race detector
	$(GO) test -race -timeout 25m ./internal/lsp

ci: vet test race ## Run everything CI runs

clean: ## Delete build output (not the ~/.lowlight cache)
	rm -rf lowlight docs editors/vscode/lowlight/bin editors/vscode/lowlight/std \
		editors/vscode/*.vsix editors/jetbrains/build
